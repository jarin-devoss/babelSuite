local cjson = require("cjson")
local http = require("resty.http")

-- A private cjson instance, so the array setting below cannot leak into other
-- plugins sharing this worker. conforms needs decoded arrays marked, to tell
-- [] from {} when it checks a value's type against a schema.
local json = cjson.new()
json.decode_array_with_array_mt(true)

-- cjson encodes an empty Lua table as {}, which the runner cannot decode into
-- a findings array — so a step where everything passed is exactly the case
-- that breaks. Same guard the consumer-lag plugin uses.
local function as_array(t) return #t == 0 and json.empty_array or t end

-- One copy of the default, because it is both sent to the endpoint and
-- reported as a span attribute. Two literals would eventually disagree and the
-- trace would name a model the plugin never called. Matches schema.cue.
local DEFAULT_MODEL = "gpt-4o-mini"
local DEFAULT_PROVIDER = "openai"

local _M = {}
_M.version  = 0.1
_M.priority = 10
_M.name     = "llm-judge"
_M.schema   = {type = "object", properties = {}, additionalProperties = false}

local function blank(v) return v == nil or v == json.null or v == "" end
local function list(v) return type(v) == "table" and v or {} end

local function snippet(text, limit)
    local s = tostring(text or ""):gsub("%s+", " ")
    limit = limit or 300
    if #s > limit then s = s:sub(1, limit) .. "..." end
    return s
end

-- The model answers each criterion independently rather than emitting one
-- overall score. Small yes/no judgements are far more repeatable than a 1-10
-- rating, and each "no" carries its own reason straight into a finding.
-- The shape is shown as a filled-in example, not a template with placeholders.
-- Small models copy a literal "yes|no" or "<one sentence>" straight through
-- into their answer, which scores every criterion as a failure.
local SYSTEM_PROMPT = [[
You grade text against criteria. Answer each criterion independently.
Reply with JSON only: no prose, no markdown fences.
Return one object with a "verdicts" array holding one entry per criterion.
Each entry has "criterion" (copied exactly from the list), "verdict", and
"reason". The "verdict" field must be the word yes or the word no, nothing else.

Example of a well-formed reply:
{"verdicts":[{"criterion":"mentions a price","verdict":"yes","reason":"it quotes $40"},{"criterion":"names a courier","verdict":"no","reason":"no carrier is named"}]}

Answer yes only when the text clearly satisfies the criterion. When it is
ambiguous or unsupported, answer no and say why.
]]

-- Models often wrap JSON in markdown fences despite instructions not to.
local function strip_fences(text)
    local inner = text:match("```%a*%s*(.-)%s*```")
    return inner or text
end

local function build_prompt(output, criteria)
    local lines = {"Criteria:"}
    for i, criterion in ipairs(criteria) do
        lines[#lines + 1] = i .. ". " .. criterion
    end
    lines[#lines + 1] = ""
    lines[#lines + 1] = "Text to grade:"
    lines[#lines + 1] = output
    return table.concat(lines, "\n")
end

local function post_json(cfg, url, headers, body, what)
    headers["Content-Type"] = "application/json"
    local httpc = http.new()
    httpc:set_timeout(cfg.timeout_ms or 30000)
    local res, err = httpc:request_uri(url, {method = "POST", body = json.encode(body), headers = headers})
    if err then return nil, what .. " unreachable: " .. err end
    if res.status < 200 or res.status >= 300 then
        return nil, what .. " returned HTTP " .. res.status .. ": " .. snippet(res.body)
    end
    local ok, decoded = pcall(json.decode, res.body or "")
    if not ok or type(decoded) ~= "table" then
        return nil, what .. " returned a non-JSON response"
    end
    return decoded, nil
end

-- ── Token accounting ────────────────────────────────────────────────────────

local BUDGET = "token budget spent"

local function n(v) return tonumber(v) or 0 end

local function record_usage(cfg, u)
    local usage = cfg._usage
    usage.calls = usage.calls + 1
    if not u then return end
    usage.input     = usage.input + (u.input or 0)
    usage.output    = usage.output + (u.output or 0)
    usage.reasoning = usage.reasoning + (u.reasoning or 0)
    usage.cached    = usage.cached + (u.cached or 0)
    usage.reported  = true
end

-- ── Model APIs ──────────────────────────────────────────────────────────────
--
-- The same four APIs skill-eval speaks, reduced to what grading needs: one
-- system prompt, one user message, and a reply that should be a JSON object.

local function provider_of(cfg) return blank(cfg.provider) and DEFAULT_PROVIDER or cfg.provider end
local function model_of(cfg) return blank(cfg.model) and DEFAULT_MODEL or tostring(cfg.model) end

local function openai_chat(cfg, prompt)
    local body = {
        model    = model_of(cfg),
        messages = {{role = "system", content = SYSTEM_PROMPT}, {role = "user", content = prompt}},
        temperature = 0,
    }
    -- Ask the server to constrain decoding to JSON. Instructions alone are not
    -- enough: models wrap the object in prose or stop mid-string, and the reply
    -- is then unparseable. Set structured=false for an endpoint that rejects
    -- the field.
    if cfg.structured ~= false then body.response_format = {type = "json_object"} end
    if cfg.max_output_tokens then body.max_tokens = cfg.max_output_tokens end

    local headers = {}
    if not blank(cfg.api_key) then
        if provider_of(cfg) == "azure" then headers["api-key"] = cfg.api_key
        else headers["Authorization"] = "Bearer " .. cfg.api_key end
    end
    local decoded, err = post_json(cfg, cfg.model_url, headers, body, "judge model")
    if err then return nil, nil, err end
    local choice = decoded.choices and decoded.choices[1]
    local content = choice and choice.message and choice.message.content
    local usage
    local u = decoded.usage
    if type(u) == "table" then
        usage = {
            input     = n(u.prompt_tokens),
            output    = n(u.completion_tokens),
            reasoning = n(type(u.completion_tokens_details) == "table" and u.completion_tokens_details.reasoning_tokens),
            cached    = n(type(u.prompt_tokens_details) == "table" and u.prompt_tokens_details.cached_tokens),
        }
    end
    return content, usage, nil
end

local function openai_responses(cfg, prompt)
    local body = {
        model        = model_of(cfg),
        instructions = SYSTEM_PROMPT,
        input        = {{role = "user", content = prompt}},
        temperature  = 0,
    }
    if cfg.structured ~= false then body.text = {format = {type = "json_object"}} end
    if cfg.max_output_tokens then body.max_output_tokens = cfg.max_output_tokens end

    local headers = {}
    if not blank(cfg.api_key) then headers["Authorization"] = "Bearer " .. cfg.api_key end
    local decoded, err = post_json(cfg, cfg.model_url, headers, body, "judge model")
    if err then return nil, nil, err end
    local texts = {}
    for _, item in ipairs(list(decoded.output)) do
        if type(item) == "table" and item.type == "message" then
            for _, part in ipairs(list(item.content)) do
                if type(part) == "table" and part.type == "output_text" and type(part.text) == "string" then
                    texts[#texts + 1] = part.text
                end
            end
        end
    end
    local usage
    local u = decoded.usage
    if type(u) == "table" then
        usage = {
            input     = n(u.input_tokens),
            output    = n(u.output_tokens),
            reasoning = n(type(u.output_tokens_details) == "table" and u.output_tokens_details.reasoning_tokens),
            cached    = n(type(u.input_tokens_details) == "table" and u.input_tokens_details.cached_tokens),
        }
    end
    return table.concat(texts, ""), usage, nil
end

local function anthropic_messages(cfg, prompt)
    local body = {
        model       = model_of(cfg),
        system      = SYSTEM_PROMPT,
        messages    = {{role = "user", content = prompt}},
        max_tokens  = cfg.max_output_tokens or 1024,
        temperature = 0,
    }
    local headers = {["anthropic-version"] = "2023-06-01"}
    if not blank(cfg.api_key) then headers["x-api-key"] = cfg.api_key end
    local decoded, err = post_json(cfg, cfg.model_url, headers, body, "judge model")
    if err then return nil, nil, err end
    local texts = {}
    for _, block in ipairs(list(decoded.content)) do
        if type(block) == "table" and block.type == "text" and type(block.text) == "string" then
            texts[#texts + 1] = block.text
        end
    end
    local usage
    local u = decoded.usage
    if type(u) == "table" then
        local cached = n(u.cache_read_input_tokens)
        usage = {
            input  = n(u.input_tokens) + n(u.cache_creation_input_tokens) + cached,
            output = n(u.output_tokens),
            cached = cached,
        }
    end
    return table.concat(texts, ""), usage, nil
end

local PROVIDERS = {
    openai               = openai_chat,
    azure                = openai_chat,
    ["openai-responses"] = openai_responses,
    anthropic            = anthropic_messages,
}

local function call_model(cfg, prompt)
    if cfg.token_budget and cfg._usage.input + cfg._usage.output >= cfg.token_budget then
        return nil, BUDGET
    end
    local content, usage, err = PROVIDERS[provider_of(cfg)](cfg, prompt)
    if err then return nil, err end
    record_usage(cfg, usage)

    if type(content) ~= "string" or content == "" then
        return nil, "judge model response carried no message content"
    end

    local parsed_ok, parsed = pcall(json.decode, strip_fences(content))
    if not parsed_ok or type(parsed) ~= "table" or type(parsed.verdicts) ~= "table" then
        -- Quote what actually came back. Without it the only way to tell a
        -- prose preamble from a truncated object from a renamed field is to
        -- reproduce the call by hand against the same model.
        return nil, "judge model did not return the expected verdicts shape; got: " .. snippet(content)
    end
    return parsed.verdicts, nil
end

-- ── Where the text comes from ───────────────────────────────────────────────

local function fetch_body(target, timeout_ms)
    local httpc = http.new()
    httpc:set_timeout(timeout_ms)
    local res, err = httpc:request_uri(target, {method = "GET"})
    if err then return nil, "could not fetch target: " .. err end
    return res.body or "", nil
end

local function random_id()
    local function hex(digits) return string.format("%0" .. digits .. "x", math.random(0, 16 ^ digits - 1)) end
    return hex(4) .. hex(4) .. "-" .. hex(4) .. "-4" .. hex(3) .. "-a" .. hex(3) .. "-" .. hex(6) .. hex(6)
end

-- parts_text joins the text parts of an A2A message or artifact. A data part
-- is kept as its JSON, so an agent that answers in structured data can still
-- be graded or checked with conforms.
local function parts_text(parts)
    local texts = {}
    for _, part in ipairs(list(parts)) do
        if type(part) == "table" then
            local kind = part.kind or part.type
            if (kind == "text" or kind == nil) and type(part.text) == "string" then
                texts[#texts + 1] = part.text
            elseif kind == "data" and part.data ~= nil then
                texts[#texts + 1] = json.encode(part.data)
            end
        end
    end
    return table.concat(texts, "\n")
end

local TERMINAL = {completed = true, failed = true, canceled = true, rejected = true,
                  ["input-required"] = true, ["auth-required"] = true}

local function a2a_call(cfg, method, params)
    local headers = {}
    if not blank(cfg.agent_api_key) then headers["Authorization"] = "Bearer " .. cfg.agent_api_key end
    local decoded, err = post_json(cfg, cfg.agent_url, headers,
        {jsonrpc = "2.0", id = random_id(), method = method, params = params}, "agent")
    if err then return nil, err end
    if type(decoded.error) == "table" then
        return nil, "agent " .. method .. " failed: " .. tostring(decoded.error.message or "unknown error")
    end
    if type(decoded.result) ~= "table" then return nil, "agent " .. method .. " returned no result" end
    return decoded.result, nil
end

-- ask_agent sends the prompt to an A2A agent with message/send and returns its
-- answer: the text of a reply message, or of a finished task's artifacts. A
-- task still running is polled with tasks/get until it ends or timeout_ms
-- passes, so the step grades the agent's final answer and not a progress note.
local function ask_agent(cfg)
    local result, err = a2a_call(cfg, "message/send", {
        message = {
            kind      = "message",
            role      = "user",
            messageId = random_id(),
            parts     = {{kind = "text", text = cfg.prompt}},
        },
        configuration = {blocking = true},
    })
    if err then return nil, err end
    if result.kind == "message" or (result.kind == nil and result.parts) then
        return parts_text(result.parts), nil
    end

    local deadline = ngx.now() + (cfg.timeout_ms or 30000) / 1000
    local state = type(result.status) == "table" and result.status.state or nil
    while not TERMINAL[state] do
        if ngx.now() >= deadline then
            return nil, "agent task " .. tostring(result.id) .. " still " .. tostring(state) .. " after timeout_ms"
        end
        ngx.sleep(0.5)
        ngx.update_time()
        result, err = a2a_call(cfg, "tasks/get", {id = result.id})
        if err then return nil, err end
        state = type(result.status) == "table" and result.status.state or nil
    end

    local status_text = type(result.status) == "table" and type(result.status.message) == "table"
        and parts_text(result.status.message.parts) or ""
    if state ~= "completed" then
        return nil, "agent task ended " .. state .. (status_text ~= "" and (": " .. snippet(status_text, 200)) or "")
    end
    local texts = {}
    for _, artifact in ipairs(list(result.artifacts)) do
        local text = type(artifact) == "table" and parts_text(artifact.parts) or ""
        if text ~= "" then texts[#texts + 1] = text end
    end
    if #texts > 0 then return table.concat(texts, "\n"), nil end
    if status_text ~= "" then return status_text, nil end
    -- Some agents put the answer only in the history.
    local history = list(result.history)
    for i = #history, 1, -1 do
        local m = history[i]
        if type(m) == "table" and m.role == "agent" then return parts_text(m.parts), nil end
    end
    return "", nil
end

-- resolve_output returns the text to grade and where it came from: output=
-- as given, else the answer of the A2A agent at agent_url=, else the body of
-- target=.
local function resolve_output(cfg)
    if not blank(cfg.output) then return cfg.output, "output", nil end
    if not blank(cfg.agent_url) then
        local text, err = ask_agent(cfg)
        if err then return nil, "agent", err end
        if text == "" then return nil, "agent", "the agent returned no text to grade" end
        return text, "agent", nil
    end
    if not blank(cfg.target) then
        local text, err = fetch_body(cfg.target, cfg.timeout_ms or 30000)
        if err then return nil, "target", err end
        if text == "" then return nil, "target", "target returned an empty body" end
        return text, "target", nil
    end
    return nil, nil, "nothing to grade: set output=, agent_url= or target="
end

-- ── Scoring ─────────────────────────────────────────────────────────────────

-- score_verdicts turns the per-criterion answers into findings and a fraction,
-- so a partial pass is visible instead of collapsing to a single boolean.
local function score_verdicts(verdicts, criteria, severity)
    local findings, passed_count = {}, 0
    local seen = {}

    for _, verdict in ipairs(verdicts) do
        local criterion = verdict.criterion or "(unnamed criterion)"
        seen[criterion] = true
        if tostring(verdict.verdict or ""):lower() == "yes" then
            passed_count = passed_count + 1
        else
            table.insert(findings, {
                label    = "judge.failed",
                severity = severity,
                detail   = criterion .. " — " .. (verdict.reason or "no reason given"),
            })
        end
    end

    -- A criterion the model skipped is not a pass; report it rather than
    -- letting the score silently improve.
    for _, criterion in ipairs(criteria) do
        if not seen[criterion] then
            table.insert(findings, {
                label    = "judge.unanswered",
                severity = severity,
                detail   = criterion .. " — the judge returned no verdict for this criterion",
            })
        end
    end

    return findings, passed_count
end

local function usage_attributes(cfg, attributes)
    local u = cfg._usage
    attributes["judge.provider"]    = provider_of(cfg)
    attributes["judge.model_calls"] = tostring(u.calls)
    -- Only when the server reported usage: a 0 would read as a free grade.
    if u.reported then
        attributes["judge.tokens_prompt"]     = tostring(u.input)
        attributes["judge.tokens_completion"] = tostring(u.output)
        attributes["judge.tokens_reasoning"]  = tostring(u.reasoning)
        attributes["judge.tokens_cached"]     = tostring(u.cached)
    end
    if cfg.token_budget then attributes["judge.token_budget"] = tostring(cfg.token_budget) end
    return attributes
end

local function run_judge(cfg, severity)
    local output, source, err = resolve_output(cfg)
    if err then return nil, err end

    local criteria = cfg.criteria or {}
    local verdicts
    verdicts, err = call_model(cfg, build_prompt(output, criteria))
    if err then return nil, err end

    local findings, passed_count = score_verdicts(verdicts, criteria, severity)
    local total = #criteria
    local score = 0
    if total > 0 then score = passed_count / total end

    local threshold = cfg.threshold or 1.0
    local passed = score >= threshold and severity ~= "warn"
    if severity == "warn" then passed = true end

    return {
        passed   = passed,
        findings = as_array(findings),
        summary  = string.format(
            "judge scored %.2f (%d/%d criteria) against a threshold of %.2f",
            score, passed_count, total, threshold
        ),
        level = (#findings == 0) and "info" or (severity == "warn" and "warn" or "error"),
        -- Added to this step's runner.run trace span. Keep these low-cardinality:
        -- the score and the model, never the prompt or a per-call id.
        attributes = usage_attributes(cfg, {
            ["judge.status"]    = "scored",
            ["judge.score"]     = string.format("%.2f", score),
            ["judge.passed"]    = tostring(passed_count),
            ["judge.total"]     = tostring(total),
            ["judge.threshold"] = string.format("%.2f", threshold),
            ["judge.model"]     = model_of(cfg),
            ["judge.source"]    = source,
        }),
    }, nil
end

-- run_consistency: grades the same text N times and fails when the judgements
-- disagree. A judge whose verdict flips between runs cannot gate a pipeline;
-- this measures that instability directly instead of trusting a single pass.
-- The text is resolved once, so an agent's answer is graded N times rather
-- than N different answers once each.
local function run_consistency(cfg, severity)
    local output, source, err = resolve_output(cfg)
    if err then return nil, err end

    local criteria = cfg.criteria or {}
    local rounds   = tonumber(cfg.rounds) or 3
    local prompt   = build_prompt(output, criteria)

    local scores = {}
    for _ = 1, rounds do
        local verdicts, cerr = call_model(cfg, prompt)
        if cerr then return nil, cerr end
        local _, passed_count = score_verdicts(verdicts, criteria, severity)
        scores[#scores + 1] = #criteria > 0 and (passed_count / #criteria) or 0
    end

    local lo, hi, sum = scores[1], scores[1], 0
    for _, s in ipairs(scores) do
        if s < lo then lo = s end
        if s > hi then hi = s end
        sum = sum + s
    end
    local spread = hi - lo
    local mean   = sum / rounds

    local max_spread = tonumber(cfg.max_spread) or 0.0
    local findings = {}
    if spread > max_spread then
        table.insert(findings, {
            label    = "judge.inconsistent",
            severity = severity,
            detail   = string.format("score ranged %.2f–%.2f across %d rounds (max spread %.2f)",
                lo, hi, rounds, max_spread),
        })
    end

    local ok = #findings == 0
    return {
        passed   = ok or severity == "warn",
        findings = as_array(findings),
        summary  = string.format("consistency: mean %.2f, spread %.2f over %d rounds", mean, spread, rounds),
        level    = ok and "info" or (severity == "warn" and "warn" or "error"),
        attributes = usage_attributes(cfg, {
            ["judge.status"] = "scored",
            ["judge.mean"]   = string.format("%.2f", mean),
            ["judge.spread"] = string.format("%.2f", spread),
            ["judge.rounds"] = tostring(rounds),
            ["judge.model"]  = model_of(cfg),
            ["judge.source"] = source,
        }),
    }, nil
end

-- run_compare: grades two candidate texts against the same criteria and reports
-- which scored higher. A finding is raised when the preferred side (default
-- "a", the baseline) does not win, so a regression in a new prompt or model is
-- visible as a step failure.
local function run_compare(cfg, severity)
    local a, b = cfg.output_a or "", cfg.output_b or ""
    if a == "" or b == "" then
        return nil, "compare needs both output_a= and output_b="
    end
    local criteria = cfg.criteria or {}

    local function grade(text)
        local verdicts, err = call_model(cfg, build_prompt(text, criteria))
        if err then return nil, err end
        local _, passed_count = score_verdicts(verdicts, criteria, severity)
        return #criteria > 0 and (passed_count / #criteria) or 0, nil
    end

    local score_a, err = grade(a)
    if err then return nil, err end
    local score_b
    score_b, err = grade(b)
    if err then return nil, err end

    local prefer = cfg.prefer or "a"
    local winner = score_a == score_b and "tie" or (score_a > score_b and "a" or "b")

    local findings = {}
    if prefer ~= winner and winner ~= "tie" then
        table.insert(findings, {
            label    = "judge.compare.regression",
            severity = severity,
            detail   = string.format("preferred '%s' but '%s' scored higher (a=%.2f b=%.2f)",
                prefer, winner, score_a, score_b),
        })
    end

    local ok = #findings == 0
    return {
        passed   = ok or severity == "warn",
        findings = as_array(findings),
        summary  = string.format("compare: a=%.2f b=%.2f winner=%s", score_a, score_b, winner),
        level    = ok and "info" or (severity == "warn" and "warn" or "error"),
        attributes = usage_attributes(cfg, {
            ["judge.status"]  = "scored",
            ["judge.score_a"] = string.format("%.2f", score_a),
            ["judge.score_b"] = string.format("%.2f", score_b),
            ["judge.winner"]  = winner,
            ["judge.model"]   = model_of(cfg),
        }),
    }, nil
end

-- ── conforms ────────────────────────────────────────────────────────────────

local function show(v)
    if v == nil or v == json.null then return "absent" end
    return json.encode(v)
end

local function schema_type(value)
    if type(value) == "string" or type(value) == "boolean" then return type(value) end
    if type(value) == "number" then return value == math.floor(value) and "integer" or "number" end
    if type(value) == "table" then
        return getmetatable(value) == json.array_mt and "array" or "object"
    end
    return "null"
end

local function type_ok(want, value)
    local got = schema_type(value)
    if want == "number" then return got == "number" or got == "integer" end
    return got == want
end

local function equal(a, b)
    if type(a) ~= type(b) then return false end
    if type(a) ~= "table" then return a == b end
    for k, v in pairs(a) do if not equal(v, b[k]) then return false end end
    for k in pairs(b) do if a[k] == nil then return false end end
    return true
end

local function sorted_keys(t)
    local keys = {}
    for key in pairs(t) do keys[#keys + 1] = key end
    table.sort(keys, function(x, y) return tostring(x) < tostring(y) end)
    return keys
end

-- check_schema is the validator skill-eval's structured operation uses: type,
-- const, enum, required, properties, additionalProperties = false, items,
-- min/maxItems, min/maxLength and the numeric bounds. $ref, pattern and the
-- combinators are not checked.
local function check_schema(schema, value, path, problems)
    if type(schema) ~= "table" then return end
    local where = path == "" and "the output" or path

    if schema.type ~= nil then
        local wants = type(schema.type) == "table" and schema.type or {schema.type}
        local ok = false
        for _, want in ipairs(wants) do if type_ok(want, value) then ok = true end end
        if not ok then
            problems[#problems + 1] = string.format("%s should be %s, got %s %s",
                where, table.concat(wants, " or "), schema_type(value), show(value))
            return
        end
    end
    if schema.const ~= nil and not equal(schema.const, value) then
        problems[#problems + 1] = string.format("%s is %s, not %s", where, show(value), json.encode(schema.const))
    end
    if type(schema.enum) == "table" then
        local allowed = false
        for _, option in ipairs(schema.enum) do if equal(option, value) then allowed = true end end
        if not allowed then
            problems[#problems + 1] = string.format("%s is %s, not one of %s", where, show(value), json.encode(schema.enum))
        end
    end

    local kind = schema_type(value)
    if kind == "string" then
        if schema.minLength and #value < schema.minLength then
            problems[#problems + 1] = string.format("%s is shorter than %d characters", where, schema.minLength)
        end
        if schema.maxLength and #value > schema.maxLength then
            problems[#problems + 1] = string.format("%s is longer than %d characters", where, schema.maxLength)
        end
    elseif kind == "number" or kind == "integer" then
        if tonumber(schema.minimum) and value < schema.minimum then
            problems[#problems + 1] = string.format("%s is %s, below the minimum %s", where, show(value), show(schema.minimum))
        end
        if tonumber(schema.maximum) and value > schema.maximum then
            problems[#problems + 1] = string.format("%s is %s, above the maximum %s", where, show(value), show(schema.maximum))
        end
        if tonumber(schema.exclusiveMinimum) and value <= schema.exclusiveMinimum then
            problems[#problems + 1] = string.format("%s is %s, not above %s", where, show(value), show(schema.exclusiveMinimum))
        end
        if tonumber(schema.exclusiveMaximum) and value >= schema.exclusiveMaximum then
            problems[#problems + 1] = string.format("%s is %s, not below %s", where, show(value), show(schema.exclusiveMaximum))
        end
    elseif kind == "object" then
        local prefix = path == "" and "" or (path .. ".")
        for _, key in ipairs(list(schema.required)) do
            if value[key] == nil or value[key] == json.null then
                problems[#problems + 1] = prefix .. key .. " is required but missing"
            end
        end
        local props = list(schema.properties)
        for _, key in ipairs(sorted_keys(props)) do
            local v = value[key]
            if v ~= nil and v ~= json.null then check_schema(props[key], v, prefix .. key, problems) end
        end
        if schema.additionalProperties == false then
            for _, key in ipairs(sorted_keys(value)) do
                if props[key] == nil then
                    problems[#problems + 1] = prefix .. tostring(key) .. " is not a property the schema allows"
                end
            end
        end
    elseif kind == "array" then
        if schema.minItems and #value < schema.minItems then
            problems[#problems + 1] = string.format("%s has %d items, fewer than %d", where, #value, schema.minItems)
        end
        if schema.maxItems and #value > schema.maxItems then
            problems[#problems + 1] = string.format("%s has %d items, more than %d", where, #value, schema.maxItems)
        end
        if type(schema.items) == "table" then
            for i, item in ipairs(value) do
                check_schema(schema.items, item, string.format("%s[%d]", path, i - 1), problems)
            end
        end
    end
end

-- run_conforms checks that the text is JSON matching output_schema. No model
-- is needed for that, so it is cheap enough to run on every answer an agent
-- gives; criteria, when listed, are graded as well, against the same text.
local function run_conforms(cfg, severity)
    local output, source, err = resolve_output(cfg)
    if err then return nil, err end

    local findings, problems = {}, {}
    local ok, value = pcall(json.decode, strip_fences(output))
    if not ok then
        findings[1] = {label = "judge.not_json", severity = severity,
                       detail = "the output is not JSON: " .. snippet(output, 200)}
    else
        check_schema(cfg._schema, value, "", problems)
        for _, problem in ipairs(problems) do
            findings[#findings + 1] = {label = "judge.schema_violation", severity = severity, detail = problem}
        end
    end

    local criteria = list(cfg.criteria)
    local graded, passed_count = 0, 0
    if #criteria > 0 then
        local verdicts, cerr = call_model(cfg, build_prompt(output, criteria))
        if cerr then return nil, cerr end
        local criteria_findings
        criteria_findings, passed_count = score_verdicts(verdicts, criteria, severity)
        for _, f in ipairs(criteria_findings) do findings[#findings + 1] = f end
        graded = #criteria
    end

    local clean = #findings == 0
    local summary = ok and string.format("conforms: %d schema problem(s)", #problems) or "conforms: the output is not JSON"
    if graded > 0 then summary = summary .. string.format(", %d/%d criteria met", passed_count, graded) end

    local attributes = {
        ["judge.status"]          = "checked",
        ["judge.json"]            = tostring(ok),
        ["judge.schema_problems"] = tostring(#problems),
        ["judge.source"]          = source,
    }
    if graded > 0 then
        attributes["judge.passed"] = tostring(passed_count)
        attributes["judge.total"]  = tostring(graded)
        attributes["judge.model"]  = model_of(cfg)
        usage_attributes(cfg, attributes)
    end
    return {
        passed   = clean or severity == "warn",
        findings = as_array(findings),
        summary  = summary,
        level    = clean and "info" or (severity == "warn" and "warn" or "error"),
        attributes = attributes,
    }, nil
end

local function reject(message)
    ngx.status = 400
    ngx.say(json.encode({error = message}))
    return ngx.exit(400)
end

local OPERATIONS = {judge = run_judge, monitor = run_judge, consistency = run_consistency,
                    compare = run_compare, conforms = run_conforms}

function _M.access(conf, ctx)
    if ngx.var.uri ~= "/_babelsuite/plugins/" .. _M.name .. "/start" then return ngx.exit(404) end
    if ngx.req.get_method() ~= "POST" then return ngx.exit(405) end

    ngx.req.read_body()
    local ok, payload = pcall(json.decode, ngx.req.get_body_data() or "{}")
    if not ok then return reject("invalid json") end

    local op  = payload.op or "judge"
    local cfg = payload.config or {}
    local handler = OPERATIONS[op]
    if not handler then
        return reject("unknown operation " .. tostring(op) .. "; use judge, monitor, consistency, compare or conforms")
    end

    -- conforms needs a model only when it also grades criteria.
    local needs_model = op ~= "conforms" or #list(cfg.criteria) > 0
    if needs_model and blank(cfg.model_url) then return reject("model_url is required") end
    if op ~= "conforms" and #list(cfg.criteria) == 0 then return reject("criteria must be a non-empty list") end
    if not PROVIDERS[provider_of(cfg)] then
        return reject("unknown provider " .. tostring(cfg.provider) .. "; use openai, openai-responses, anthropic or azure")
    end
    if not blank(cfg.agent_url) and blank(cfg.prompt) then
        return reject("agent_url needs prompt=, the message sent to the agent")
    end
    if op == "conforms" then
        local decoded_ok, schema = pcall(json.decode, cfg.output_schema or "")
        if not decoded_ok or type(schema) ~= "table" then
            return reject("conforms needs output_schema=, a JSON schema object as a string")
        end
        cfg._schema = schema
    end

    cfg.token_budget = tonumber(cfg.token_budget)
    if cfg.token_budget and cfg.token_budget <= 0 then cfg.token_budget = nil end
    cfg.max_output_tokens = tonumber(cfg.max_output_tokens)
    cfg._usage = {input = 0, output = 0, reasoning = 0, cached = 0, calls = 0, reported = false}

    -- monitor reports the same verdicts but never blocks the suite.
    local severity = (op == "monitor") and "warn" or (cfg.severity or "critical")

    local result, err = handler(cfg, severity)
    if err then
        -- A model that is unreachable, or that answers unusably, is a step
        -- outcome rather than a transport fault. Reporting it as a 200 with
        -- passed=false lets the finding, the summary and the span attributes
        -- all reach the run; a 500 discards every one of them, and it also
        -- broke monitor's promise never to block the suite.
        local over = err == BUDGET
        local detail = over and string.format("used %d tokens of a %d token budget before the grade was done",
            cfg._usage.input + cfg._usage.output, cfg.token_budget) or err
        result = {
            passed   = (op == "monitor"),
            findings = {{
                label    = over and "judge.over_budget" or "judge.unavailable",
                severity = (op == "monitor") and "warn" or "critical",
                detail   = detail,
            }},
            summary = "judge did not produce a score: " .. detail,
            level   = (op == "monitor") and "warn" or "error",
            attributes = usage_attributes(cfg, {
                ["judge.status"] = over and "over_budget" or "unavailable",
                ["judge.model"]  = model_of(cfg),
            }),
        }
    end

    ngx.status = 200
    ngx.header["Content-Type"] = "application/json"
    ngx.say(json.encode(result))
    return ngx.exit(200)
end

return _M
