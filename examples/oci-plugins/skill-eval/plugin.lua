local cjson = require("cjson")
local http = require("resty.http")

-- A private cjson instance, so the array setting below cannot leak into other
-- plugins sharing this worker. Decoded arrays keep an array marker: a skill's
-- parameter schema with `"required": []` must go back out as [] and not {},
-- or the model endpoint rejects the tool definition.
local json = cjson.new()
json.decode_array_with_array_mt(true)

-- cjson encodes an empty Lua table as {}, which the runner cannot decode into
-- a findings array — so a step where everything passed is exactly the case
-- that breaks. Same guard the consumer-lag plugin uses.
local function as_array(t) return #t == 0 and json.empty_array or t end

-- One copy of the default, because it is both sent to the endpoint and
-- reported as a span attribute. Matches schema.cue.
local DEFAULT_MODEL = "gpt-4o-mini"
local DEFAULT_PROVIDER = "openai"

local _M = {}
_M.version  = 0.1
_M.priority = 10
_M.name     = "skill-eval"
_M.schema   = {type = "object", properties = {}, additionalProperties = false}

-- Starlark None arrives as JSON null, which cjson decodes to a sentinel rather
-- than nil. A case that expects no skill is written either way.
local function blank(v) return v == nil or v == json.null or v == "" end

local function list(v) return type(v) == "table" and v or {} end

local function snippet(text, limit)
    local s = tostring(text or ""):gsub("%s+", " ")
    limit = limit or 300
    if #s > limit then s = s:sub(1, limit) .. "..." end
    return s
end

-- Findings name the case by position and the start of its prompt. The whole
-- prompt would bury the verdict; the index alone makes the reader count.
local function case_label(i, case)
    local prompt = tostring(case.prompt or ""):gsub("%s+", " ")
    if #prompt > 60 then prompt = prompt:sub(1, 57) .. "..." end
    return string.format("case %d (%q)", i, prompt)
end

-- Models often wrap JSON in markdown fences despite instructions not to.
local function strip_fences(text)
    return text:match("```%a*%s*(.-)%s*```") or text
end

-- A tool call's arguments arrive as a JSON string from the OpenAI APIs and as
-- an object from the Anthropic one. Both shapes are kept as they came, and
-- converted only where an API wants the other.
local function args_string(arguments)
    if type(arguments) == "string" then return arguments end
    if type(arguments) == "table" then return json.encode(arguments) end
    return "{}"
end

local function args_table(arguments)
    if type(arguments) == "table" then return arguments, nil end
    if blank(arguments) then return {}, nil end
    local ok, decoded = pcall(json.decode, arguments)
    if not ok or type(decoded) ~= "table" then return nil, "not a JSON object" end
    return decoded, nil
end

-- ── Token accounting ────────────────────────────────────────────────────────

-- Usage is kept apart for the agent under test and for the judge, because
-- only the agent's tokens say what the skill costs in production. A budget
-- covers both: it is there to stop an eval running away with the bill.
local function new_usage()
    local function side() return {input = 0, output = 0, reasoning = 0, cached = 0, calls = 0, reported = false} end
    return {agent = side(), judge = side()}
end

local function record_usage(cfg, who, u)
    local side = cfg._usage[who]
    side.calls = side.calls + 1
    if not u then return end
    side.input     = side.input + (u.input or 0)
    side.output    = side.output + (u.output or 0)
    side.reasoning = side.reasoning + (u.reasoning or 0)
    side.cached    = side.cached + (u.cached or 0)
    side.reported  = true
end

local function tokens_used(cfg)
    local u = cfg._usage
    return u.agent.input + u.agent.output + u.judge.input + u.judge.output
end

local BUDGET = "token budget spent"

-- ── Model APIs ──────────────────────────────────────────────────────────────
--
-- The evaluators speak one neutral shape and each provider translates it:
--
--   request:  {system, messages, tools, temperature, json, schema, strict}
--     messages: {role = "user", content}
--               {role = "assistant", content, calls = {{id, name, arguments}}}
--               {role = "tool", call_id, name, content}
--     tools:    {{name, description, parameters}}
--   reply:    {content, calls = {{id, name, arguments}}, usage}
--
-- so trigger, trajectory and the rest are written once, and an agent that
-- runs on the Responses or Messages API is measured the same way as one on
-- chat completions.

local function n(v) return tonumber(v) or 0 end

local function post_json(cfg, url, headers, body)
    headers["Content-Type"] = "application/json"
    local httpc = http.new()
    httpc:set_timeout(cfg.timeout_ms or 30000)
    local res, err = httpc:request_uri(url, {method = "POST", body = json.encode(body), headers = headers})
    if err then return nil, "model unreachable: " .. err end
    if res.status < 200 or res.status >= 300 then
        return nil, "model returned HTTP " .. res.status .. ": " .. snippet(res.body)
    end
    local ok, decoded = pcall(json.decode, res.body or "")
    if not ok or type(decoded) ~= "table" then
        return nil, "model returned a non-JSON response"
    end
    return decoded, nil
end

local JSON_ONLY = "Reply with one JSON value only: no prose, no markdown fences."

-- chat completions; also the shape Azure OpenAI, Ollama, vLLM, LiteLLM and
-- most local servers accept.
local function openai_chat(cfg, ep, req)
    local messages = {}
    if not blank(req.system) then messages[1] = {role = "system", content = req.system} end
    for _, m in ipairs(req.messages) do
        if m.role == "assistant" and m.calls and #m.calls > 0 then
            local calls = {}
            for i, c in ipairs(m.calls) do
                calls[i] = {id = c.id, type = "function",
                            ["function"] = {name = c.name, arguments = args_string(c.arguments)}}
            end
            messages[#messages + 1] = {role = "assistant",
                content = blank(m.content) and json.null or m.content, tool_calls = calls}
        elseif m.role == "tool" then
            messages[#messages + 1] = {role = "tool", tool_call_id = m.call_id, content = m.content}
        else
            messages[#messages + 1] = {role = m.role, content = m.content}
        end
    end

    local body = {model = ep.model, messages = messages, temperature = req.temperature or 0}
    if req.tools and #req.tools > 0 then
        local tools = {}
        for i, t in ipairs(req.tools) do
            tools[i] = {type = "function", ["function"] = {name = t.name, description = t.description, parameters = t.parameters}}
        end
        body.tools = tools
    end
    if req.schema then
        body.response_format = {type = "json_schema",
            json_schema = {name = "answer", schema = req.schema, strict = req.strict == true}}
    elseif req.json then
        body.response_format = {type = "json_object"}
    end
    if cfg.max_output_tokens then body.max_tokens = cfg.max_output_tokens end

    local headers = {}
    if not blank(ep.api_key) then
        if ep.provider == "azure" then headers["api-key"] = ep.api_key
        else headers["Authorization"] = "Bearer " .. ep.api_key end
    end
    local decoded, err = post_json(cfg, ep.url, headers, body)
    if err then return nil, err end

    local choice = decoded.choices and decoded.choices[1]
    local message = choice and choice.message
    if type(message) ~= "table" then return nil, "model response carried no message" end

    local calls = {}
    for _, call in ipairs(list(message.tool_calls)) do
        local fn = type(call) == "table" and call["function"]
        if type(fn) == "table" and not blank(fn.name) then
            calls[#calls + 1] = {id = call.id, name = fn.name, arguments = fn.arguments}
        end
    end
    -- Older servers still answer with the pre-tools function_call field.
    if #calls == 0 and type(message.function_call) == "table" and not blank(message.function_call.name) then
        calls[1] = {name = message.function_call.name, arguments = message.function_call.arguments}
    end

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
    return {content = type(message.content) == "string" and message.content or "", calls = calls, usage = usage}, nil
end

-- The OpenAI Responses API: the conversation is a list of items, a tool call
-- and its result are items of their own, and the system prompt is
-- `instructions`.
local function openai_responses(cfg, ep, req)
    local input = {}
    for _, m in ipairs(req.messages) do
        if m.role == "assistant" then
            if not blank(m.content) then input[#input + 1] = {role = "assistant", content = m.content} end
            for _, c in ipairs(m.calls or {}) do
                input[#input + 1] = {type = "function_call", call_id = c.id, name = c.name,
                                     arguments = args_string(c.arguments)}
            end
        elseif m.role == "tool" then
            input[#input + 1] = {type = "function_call_output", call_id = m.call_id, output = m.content}
        else
            input[#input + 1] = {role = m.role, content = m.content}
        end
    end

    local body = {model = ep.model, input = input, temperature = req.temperature or 0}
    if not blank(req.system) then body.instructions = req.system end
    if req.tools and #req.tools > 0 then
        local tools = {}
        for i, t in ipairs(req.tools) do
            -- strict defaults to on here, and strict mode refuses any schema
            -- with an optional property: the skill's schema is sent as written.
            tools[i] = {type = "function", name = t.name, description = t.description,
                        parameters = t.parameters, strict = false}
        end
        body.tools = tools
    end
    if req.schema then
        body.text = {format = {type = "json_schema", name = "answer", schema = req.schema, strict = req.strict == true}}
    elseif req.json then
        body.text = {format = {type = "json_object"}}
    end
    if cfg.max_output_tokens then body.max_output_tokens = cfg.max_output_tokens end

    local headers = {}
    if not blank(ep.api_key) then headers["Authorization"] = "Bearer " .. ep.api_key end
    local decoded, err = post_json(cfg, ep.url, headers, body)
    if err then return nil, err end
    if type(decoded.output) ~= "table" then return nil, "model response carried no output" end

    local texts, calls = {}, {}
    for _, item in ipairs(decoded.output) do
        if type(item) == "table" and item.type == "function_call" and not blank(item.name) then
            calls[#calls + 1] = {id = item.call_id or item.id, name = item.name, arguments = item.arguments}
        elseif type(item) == "table" and item.type == "message" then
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
    return {content = table.concat(texts, ""), calls = calls, usage = usage}, nil
end

-- The Anthropic Messages API: content is a list of blocks, a tool call is a
-- tool_use block, and its result goes back as a tool_result block inside the
-- next user message. max_tokens is required.
local function anthropic_messages(cfg, ep, req)
    local messages = {}
    for _, m in ipairs(req.messages) do
        if m.role == "assistant" then
            local blocks = {}
            if not blank(m.content) then blocks[1] = {type = "text", text = m.content} end
            for _, c in ipairs(m.calls or {}) do
                local input = args_table(c.arguments) or {}
                blocks[#blocks + 1] = {type = "tool_use", id = c.id, name = c.name, input = input}
            end
            messages[#messages + 1] = {role = "assistant", content = blocks}
        elseif m.role == "tool" then
            -- Results of one turn's calls share a single user message.
            local block = {type = "tool_result", tool_use_id = m.call_id, content = m.content}
            local last = messages[#messages]
            if last and last.role == "user" and type(last.content) == "table" and last._results then
                last.content[#last.content + 1] = block
            else
                messages[#messages + 1] = {role = "user", content = {block}, _results = true}
            end
        else
            messages[#messages + 1] = {role = "user", content = m.content}
        end
    end
    for _, m in ipairs(messages) do m._results = nil end

    -- No JSON mode is sent: the instruction and the schema go in the system
    -- prompt, and the answer is checked the same way as on every provider.
    local system = req.system
    if req.json or req.schema then
        local extra = JSON_ONLY
        if req.schema then extra = extra .. "\nThe value must match this JSON schema:\n" .. json.encode(req.schema) end
        system = blank(system) and extra or (system .. "\n\n" .. extra)
    end

    local body = {model = ep.model, messages = messages, max_tokens = cfg.max_output_tokens or 1024,
                  temperature = req.temperature or 0}
    if not blank(system) then body.system = system end
    if req.tools and #req.tools > 0 then
        local tools = {}
        for i, t in ipairs(req.tools) do
            tools[i] = {name = t.name, description = t.description, input_schema = t.parameters}
        end
        body.tools = tools
    end

    local headers = {["anthropic-version"] = "2023-06-01"}
    if not blank(ep.api_key) then headers["x-api-key"] = ep.api_key end
    local decoded, err = post_json(cfg, ep.url, headers, body)
    if err then return nil, err end
    if type(decoded.content) ~= "table" then return nil, "model response carried no content" end

    local texts, calls = {}, {}
    for _, block in ipairs(decoded.content) do
        if type(block) == "table" and block.type == "text" and type(block.text) == "string" then
            texts[#texts + 1] = block.text
        elseif type(block) == "table" and block.type == "tool_use" and not blank(block.name) then
            calls[#calls + 1] = {id = block.id, name = block.name, arguments = type(block.input) == "table" and block.input or {}}
        end
    end

    local usage
    local u = decoded.usage
    if type(u) == "table" then
        -- input_tokens leaves out the cached part; add it back so the count
        -- means the same as prompt_tokens on the other APIs.
        local cached = n(u.cache_read_input_tokens)
        usage = {
            input  = n(u.input_tokens) + n(u.cache_creation_input_tokens) + cached,
            output = n(u.output_tokens),
            cached = cached,
        }
    end
    return {content = table.concat(texts, ""), calls = calls, usage = usage}, nil
end

local PROVIDERS = {
    openai             = openai_chat,
    azure              = openai_chat,
    ["openai-responses"] = openai_responses,
    anthropic          = anthropic_messages,
}

-- endpoint resolves where a call goes. The judge defaults to the agent's
-- endpoint, field by field, so a suite names a second model only when it
-- wants one.
local function endpoint(cfg, who)
    local agent = {
        url      = cfg.model_url,
        model    = blank(cfg.model) and DEFAULT_MODEL or cfg.model,
        api_key  = cfg.api_key,
        provider = blank(cfg.provider) and DEFAULT_PROVIDER or cfg.provider,
    }
    if who ~= "judge" then return agent end
    return {
        url      = blank(cfg.judge_url) and agent.url or cfg.judge_url,
        model    = blank(cfg.judge_model) and agent.model or cfg.judge_model,
        api_key  = blank(cfg.judge_api_key) and agent.api_key or cfg.judge_api_key,
        provider = blank(cfg.judge_provider) and agent.provider or cfg.judge_provider,
    }
end

-- chat makes one model call. A budget that is already spent stops the call
-- before it is made, so the eval never goes further over it than one reply.
local function chat(cfg, who, req)
    if cfg.token_budget and tokens_used(cfg) >= cfg.token_budget then
        cfg._over_budget = true
        return nil, BUDGET
    end
    local ep = endpoint(cfg, who)
    local reply, err = PROVIDERS[ep.provider](cfg, ep, req)
    if err then return nil, (who == "judge" and "judge " or "") .. err end
    record_usage(cfg, who, reply.usage)
    return reply, nil
end

-- ── MCP ─────────────────────────────────────────────────────────────────────
--
-- With mcp_url set, the tools an MCP server lists are offered to the agent
-- beside the suite's skills, and trajectory runs their calls on that server.
-- This is the Streamable HTTP transport: JSON-RPC over POST, each reply either
-- plain JSON or a short event stream, and a session id the server may issue
-- at initialize.

local MCP_PROTOCOL = "2025-06-18"

local function sse_payloads(text)
    local out, data = {}, {}
    for line in (text .. "\n"):gmatch("([^\n]*)\n") do
        line = line:gsub("\r$", "")
        if line == "" then
            if #data > 0 then out[#out + 1] = table.concat(data, "\n"); data = {} end
        elseif line:sub(1, 5) == "data:" then
            data[#data + 1] = (line:sub(6):gsub("^ ", ""))
        end
    end
    if #data > 0 then out[#out + 1] = table.concat(data, "\n") end
    return out
end

local function mcp_post(cfg, message)
    local headers = {
        ["Content-Type"] = "application/json",
        ["Accept"]       = "application/json, text/event-stream",
    }
    if cfg._mcp_session then headers["Mcp-Session-Id"] = cfg._mcp_session end
    if cfg._mcp_protocol then headers["MCP-Protocol-Version"] = cfg._mcp_protocol end
    if not blank(cfg.mcp_api_key) then headers["Authorization"] = "Bearer " .. cfg.mcp_api_key end

    local httpc = http.new()
    httpc:set_timeout(cfg.timeout_ms or 30000)
    local res, err = httpc:request_uri(cfg.mcp_url, {method = "POST", body = json.encode(message), headers = headers})
    if err then return nil, "MCP server unreachable: " .. err end
    local session = res.headers and res.headers["Mcp-Session-Id"]
    if not blank(session) then cfg._mcp_session = session end
    if message.id == nil then return {}, nil end -- a notification has no reply
    if res.status < 200 or res.status >= 300 then
        return nil, "MCP " .. message.method .. " returned HTTP " .. res.status .. ": " .. snippet(res.body)
    end

    local candidates = {res.body or ""}
    local ctype = tostring(res.headers and res.headers["Content-Type"] or "")
    if ctype:find("text/event-stream", 1, true) then candidates = sse_payloads(res.body or "") end
    for _, payload in ipairs(candidates) do
        local ok, decoded = pcall(json.decode, payload)
        if ok and type(decoded) == "table" and tonumber(decoded.id) == message.id then
            if type(decoded.error) == "table" then
                return nil, "MCP " .. message.method .. " failed: " .. tostring(decoded.error.message or "unknown error")
            end
            return type(decoded.result) == "table" and decoded.result or {}, nil
        end
    end
    return nil, "MCP " .. message.method .. " returned no reply to request " .. message.id
end

local function mcp_request(cfg, method, params)
    cfg._mcp_id = (cfg._mcp_id or 0) + 1
    return mcp_post(cfg, {jsonrpc = "2.0", id = cfg._mcp_id, method = method, params = params or {}})
end

-- mcp_discover initializes a session and lists the server's tools, following
-- the pagination cursor. mcp_tools, when set, is an allow-list: the agent is
-- offered only the tools it names, the way a deployed agent is.
local function mcp_discover(cfg)
    local init, err = mcp_request(cfg, "initialize", {
        protocolVersion = MCP_PROTOCOL,
        capabilities    = {},
        clientInfo      = {name = "babelsuite-skill-eval", version = "1.1.0"},
    })
    if err then return nil, err end
    if not blank(init.protocolVersion) then cfg._mcp_protocol = init.protocolVersion end
    local _, nerr = mcp_post(cfg, {jsonrpc = "2.0", method = "notifications/initialized"})
    if nerr then return nil, nerr end

    local tools, cursor, pages = {}, nil, 0
    repeat
        local result, lerr = mcp_request(cfg, "tools/list", cursor and {cursor = cursor} or {})
        if lerr then return nil, lerr end
        for _, tool in ipairs(list(result.tools)) do
            if type(tool) == "table" and not blank(tool.name) then tools[#tools + 1] = tool end
        end
        cursor = not blank(result.nextCursor) and result.nextCursor or nil
        pages = pages + 1
    until not cursor or pages >= 20

    local allowed = list(cfg.mcp_tools)
    if #allowed == 0 then return tools, nil end
    local by_name, picked = {}, {}
    for _, tool in ipairs(tools) do by_name[tool.name] = tool end
    for _, name in ipairs(allowed) do
        if not by_name[name] then
            return nil, "mcp_tools names " .. tostring(name) .. ", which the MCP server does not list"
        end
        picked[#picked + 1] = by_name[name]
    end
    return picked, nil
end

local function mcp_call(cfg, name, args)
    local result, err = mcp_request(cfg, "tools/call", {name = name, arguments = args})
    if err then return nil, err end
    local parts = {}
    for _, part in ipairs(list(result.content)) do
        if type(part) == "table" and part.type == "text" then parts[#parts + 1] = tostring(part.text or "")
        else parts[#parts + 1] = json.encode(part) end
    end
    if #parts == 0 and type(result.structuredContent) == "table" then
        parts[1] = json.encode(result.structuredContent)
    end
    local text = table.concat(parts, "\n")
    -- A tool error goes back to the agent as text, the way a real host passes
    -- it on: how the agent recovers is part of what trajectory measures.
    if result.isError == true then text = "error: " .. text end
    return text, nil
end

-- ── The agent under test ────────────────────────────────────────────────────

-- Each skill is offered to the model as a function tool. Its description is
-- the only thing the model has to route on, which is exactly what `trigger`
-- measures: whether the descriptions tell the skills apart.
local function skill_tools(skills)
    local tools = {}
    for _, skill in ipairs(skills) do
        tools[#tools + 1] = {
            name        = skill.name,
            description = blank(skill.description) and "" or skill.description,
            parameters  = skill.parameters or {type = "object", properties = {}},
        }
    end
    return tools
end

local function user_turn(prompt) return {{role = "user", content = prompt}} end

local function now_ms()
    ngx.update_time()
    return ngx.now() * 1000
end

-- ask_agent returns every call the model made and how long it took to answer.
-- Temperature is 0 unless the operation is measuring variation on purpose.
local function ask_agent(cfg, prompt, temperature)
    local started = now_ms()
    local reply, err = chat(cfg, "agent", {
        system      = cfg.system,
        messages    = user_turn(prompt),
        tools       = skill_tools(cfg.skills),
        temperature = temperature or 0,
    })
    if err then return nil, nil, err end
    return reply.calls, now_ms() - started, nil
end

-- first_call returns the skill the agent reached for first and its raw
-- arguments, or nil when it answered in prose. trigger and arguments only
-- judge that first choice; sequence looks at all of them.
local function first_call(calls)
    local call = calls[1]
    if not call then return nil, nil end
    return call.name, call.arguments
end

-- route_finding compares the chosen skill with the expected one. It returns
-- nil when the case passed.
local function route_finding(label, expect, chosen, severity)
    if blank(expect) then
        if chosen == nil then return nil end
        return {label = "skill.false_trigger", severity = severity,
                detail = label .. " — expected no skill, the model called " .. chosen}
    end
    if chosen == nil then
        return {label = "skill.missed", severity = severity,
                detail = label .. " — expected " .. expect .. ", the model called no skill"}
    end
    if chosen ~= expect then
        return {label = "skill.misrouted", severity = severity,
                detail = label .. " — expected " .. expect .. ", the model called " .. chosen}
    end
    return nil
end

-- ── trigger / monitor ───────────────────────────────────────────────────────

local function eval_trigger(cfg, case, label, severity)
    local calls, _, err = ask_agent(cfg, case.prompt)
    if err then return nil, err end
    local finding = route_finding(label, case.expect, first_call(calls), severity)
    return finding and {finding} or {}, nil
end

-- ── consistency ─────────────────────────────────────────────────────────────

-- eval_consistency asks the same prompt several times at a non-zero
-- temperature. One correct answer at temperature 0 says nothing about an agent
-- that is sampled in production; a skill picked 3 times in 5 is a coin flip
-- with a good description.
--
-- The step's score is pass^k: a case passes only when every sample is right.
-- pass@k — right at least once — is reported beside it, because the gap
-- between the two is how unreliable the routing is.
local function eval_consistency(cfg, case, label, severity, _, stats)
    local samples = cfg.samples or 5
    local temperature = cfg.temperature or 0.7
    local tally, order, correct = {}, {}, 0
    for _ = 1, samples do
        local calls, _, err = ask_agent(cfg, case.prompt, temperature)
        if err then return nil, err end
        local chosen = first_call(calls)
        if route_finding(label, case.expect, chosen, severity) == nil then correct = correct + 1 end
        local key = chosen or "no skill"
        if not tally[key] then tally[key] = 0; order[#order + 1] = key end
        tally[key] = tally[key] + 1
    end
    if correct > 0 then stats.any_correct = stats.any_correct + 1 end
    if correct == samples then return {}, nil end

    local spread = {}
    for _, key in ipairs(order) do spread[#spread + 1] = string.format("%s %d/%d", key, tally[key], samples) end
    return {{
        label = "skill.unstable", severity = severity,
        detail = string.format("%s — expected %s every time, got %s",
            label, blank(case.expect) and "no skill" or case.expect, table.concat(spread, ", ")),
    }}, nil
end

-- ── sequence ────────────────────────────────────────────────────────────────

-- in_order reports whether expected appears in got in the same order, with
-- other calls allowed around and between its steps.
local function in_order(expected, got)
    local next_step = 1
    for _, name in ipairs(got) do
        if name == expected[next_step] then next_step = next_step + 1 end
    end
    return next_step > #expected
end

local function show_list(names) return #names == 0 and "no skills" or table.concat(names, " → ") end

local function sequence_finding(cfg, case, label, severity, got)
    local same
    if cfg.sequence_match == "in_order" then
        same = in_order(case.sequence, got)
    else
        same = #got == #case.sequence
        for i = 1, #case.sequence do
            if got[i] ~= case.sequence[i] then same = false end
        end
    end
    if same then return nil end
    return {
        label = "skill.wrong_sequence", severity = severity,
        detail = label .. " — expected " .. show_list(case.sequence) .. ", the model called " .. show_list(got),
    }
end

-- eval_sequence checks every skill the model called in its first reply, in
-- order. Some prompts need more than one skill — look the order up, then
-- refund it — and a model that only makes the first call passes trigger while
-- leaving the job undone. trajectory checks the same across a whole loop.
--
-- sequence_match = "exact" (the default) wants those calls and nothing else.
-- "in_order" only wants the listed calls to happen in that order: an agent
-- that also checks shipping on the way still did the job, and an exact match
-- would fail it for taking a valid route.
local function eval_sequence(cfg, case, label, severity)
    local calls, _, err = ask_agent(cfg, case.prompt)
    if err then return nil, err end
    local got = {}
    for i, call in ipairs(calls) do got[i] = call.name end
    local finding = sequence_finding(cfg, case, label, severity, got)
    return finding and {finding} or {}, nil
end

-- ── latency ─────────────────────────────────────────────────────────────────

-- eval_latency times each answer against max_latency_ms. Routing is still
-- checked, so a fast wrong answer does not count as a pass.
local function eval_latency(cfg, case, label, severity, _, stats)
    local calls, elapsed, err = ask_agent(cfg, case.prompt)
    if err then return nil, err end
    stats.timings[#stats.timings + 1] = elapsed

    local findings = {}
    local limit = cfg.max_latency_ms or 5000
    if elapsed > limit then
        findings[1] = {
            label = "skill.slow", severity = severity,
            detail = string.format("%s — answered in %d ms, over the %d ms budget",
                label, math.floor(elapsed), limit),
        }
    end
    local routed = route_finding(label, case.expect, first_call(calls), severity)
    if routed then findings[#findings + 1] = routed end
    return findings, nil
end

-- ── values and schemas ──────────────────────────────────────────────────────

-- matches reports whether the model's value satisfies the expected one.
-- Objects match on the expected keys only, so a case pins the arguments it
-- cares about without restating every optional one. Arrays match exactly.
-- Numbers compare by value, because models often send 42 as "42".
local function matches(expected, actual)
    if expected == json.null then return actual == nil or actual == json.null end
    if type(expected) == "number" then return tonumber(actual) == expected end
    if type(expected) ~= "table" then return expected == actual end
    if type(actual) ~= "table" then return false end
    if getmetatable(expected) == json.array_mt then
        if #expected ~= #actual then return false end
        for i = 1, #expected do
            if not matches(expected[i], actual[i]) then return false end
        end
        return true
    end
    for key, value in pairs(expected) do
        if not matches(value, actual[key]) then return false end
    end
    return true
end

local function show(v)
    if v == nil or v == json.null then return "absent" end
    return json.encode(v)
end

-- JSON schema types, judged the way the API behind a tool would: "1001" is not
-- an integer, even though matches() above accepts it as the value 1001.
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

-- equal is strict: const and enum compare the value exactly, as a validator
-- would, unlike matches().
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

-- check_schema validates a value against a JSON schema: type (one or a list),
-- const, enum, required, properties, additionalProperties = false, items,
-- min/maxItems, min/maxLength and the numeric bounds. That is the part of JSON
-- schema that tool definitions and answer formats use; $ref, pattern and the
-- combinators are not checked. Problems are collected, not stopped at, so one
-- run names every way the answer is wrong.
local function check_schema(schema, value, path, problems)
    if type(schema) ~= "table" then return end
    local where = path == "" and "the answer" or path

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

local function schema_problems(schema, value)
    local problems = {}
    check_schema(schema, value, "", problems)
    return problems
end

-- arg_findings checks one call's arguments against its skill's schema and the
-- case's expected values.
local function arg_findings(cfg, case, label, severity, skill, raw)
    local args, aerr = args_table(raw)
    if aerr then
        return {{label = "skill.bad_args", severity = severity,
                 detail = label .. " — arguments are not a JSON object: " .. snippet(raw, 200)}}
    end

    local findings = {}
    if cfg.check_schema ~= false then
        for _, problem in ipairs(schema_problems(skill.parameters, args)) do
            findings[#findings + 1] = {
                label = "skill.schema_violation", severity = severity,
                detail = label .. " — " .. skill.name .. "." .. problem,
            }
        end
    end
    -- Sorted so a failing case reports its keys in the same order every run.
    for _, key in ipairs(sorted_keys(case.args or {})) do
        local want = case.args[key]
        if not matches(want, args[key]) then
            findings[#findings + 1] = {
                label = "skill.wrong_args", severity = severity,
                detail = string.format("%s — %s.%s: expected %s, got %s",
                    label, skill.name, key, show(want), show(args[key])),
            }
        end
    end
    return findings
end

-- ── arguments ───────────────────────────────────────────────────────────────

local function eval_arguments(cfg, case, label, severity, skills_by_name)
    local calls, _, err = ask_agent(cfg, case.prompt)
    if err then return nil, err end
    local chosen, raw = first_call(calls)

    local routed = route_finding(label, case.expect, chosen, severity)
    if routed then return {routed}, nil end
    return arg_findings(cfg, case, label, severity, skills_by_name[chosen], raw), nil
end

-- ── judging ─────────────────────────────────────────────────────────────────

-- The grading prompt is the one llm-judge uses, for the same reason: small
-- yes/no judgements are far more repeatable than a rating, and the example is
-- filled in because small models copy placeholders straight through.
local JUDGE_PROMPT = [[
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

local function judge(cfg, answer, criteria)
    local lines = {"Criteria:"}
    for i, criterion in ipairs(criteria) do lines[#lines + 1] = i .. ". " .. criterion end
    lines[#lines + 1] = ""
    lines[#lines + 1] = "Text to grade:"
    lines[#lines + 1] = answer

    local reply, err = chat(cfg, "judge", {
        system      = JUDGE_PROMPT,
        messages    = user_turn(table.concat(lines, "\n")),
        temperature = 0,
        json        = cfg.structured ~= false,
    })
    if err then return nil, err end

    local content = reply.content
    if blank(content) then return nil, "judge response carried no message content" end
    local ok, parsed = pcall(json.decode, strip_fences(content))
    if not ok or type(parsed) ~= "table" or type(parsed.verdicts) ~= "table" then
        return nil, "judge did not return the expected verdicts shape; got: " .. snippet(content)
    end
    return parsed.verdicts, nil
end

-- grade has the judge grade an answer against a case's criteria. It returns
-- the findings, and how many criteria the answer met.
local function grade(cfg, answer, case, label, severity)
    local verdicts, err = judge(cfg, answer, case.criteria)
    if err then return nil, nil, err end

    local findings, seen, met = {}, {}, 0
    for _, verdict in ipairs(verdicts) do
        local criterion = verdict.criterion or "(unnamed criterion)"
        seen[criterion] = true
        if tostring(verdict.verdict or ""):lower() == "yes" then
            met = met + 1
        else
            findings[#findings + 1] = {
                label = "skill.criterion_failed", severity = severity,
                detail = label .. " — " .. criterion .. " — " .. tostring(verdict.reason or "no reason given"),
            }
        end
    end
    -- A criterion the judge skipped is not a pass.
    for _, criterion in ipairs(case.criteria) do
        if not seen[criterion] then
            findings[#findings + 1] = {
                label = "skill.unanswered", severity = severity,
                detail = label .. " — " .. criterion .. " — the judge returned no verdict",
            }
        end
    end
    return findings, met, nil
end

-- answer_and_grade has the agent answer a case's prompt under the given system
-- prompt, with no tools, and has the judge grade the answer.
local function answer_and_grade(cfg, system, case, label, severity)
    local reply, err = chat(cfg, "agent", {system = system, messages = user_turn(case.prompt), temperature = 0})
    if err then return nil, nil, err end
    if blank(reply.content) then
        return {{label = "skill.no_answer", severity = severity,
                 detail = label .. " — the model returned no text"}}, 0, nil
    end
    return grade(cfg, reply.content, case, label, severity)
end

local function with_skill(cfg, skill)
    if not skill or blank(skill.instructions) then return cfg.system end
    if blank(cfg.system) then return skill.instructions end
    return cfg.system .. "\n\n" .. skill.instructions
end

-- ── outcome / uplift ────────────────────────────────────────────────────────

-- eval_outcome loads the expected skill's instructions as the system prompt,
-- the way an agent reads a skill's body once it has chosen it, and grades the
-- answer. Routing is not retested here; trigger covers that.
local function eval_outcome(cfg, case, label, severity, skills_by_name)
    local findings, _, err = answer_and_grade(cfg, with_skill(cfg, skills_by_name[case.expect]), case, label, severity)
    return findings, err
end

-- eval_uplift answers each case twice — once with the skill's instructions
-- loaded and once without — and grades both. A skill earns its place only if
-- the answer gets better: when the base model already meets the criteria
-- without it, the skill costs context and adds nothing, and the step should
-- say so. A case passes when the skill gains at least min_gain criteria.
local function eval_uplift(cfg, case, label, severity, skills_by_name, stats)
    local _, with_met, err = answer_and_grade(cfg, with_skill(cfg, skills_by_name[case.expect]), case, label, severity)
    if err then return nil, err end
    local _, without_met, berr = answer_and_grade(cfg, cfg.system, case, label, severity)
    if berr then return nil, berr end

    local gain = with_met - without_met
    stats.gain = stats.gain + gain
    if gain >= (cfg.min_gain or 1) then return {}, nil end

    local total = #case.criteria
    local why = ""
    if gain < 0 then
        why = "; the skill makes the answer worse"
    elseif without_met == total then
        why = "; the base model already does this"
    end
    return {{
        label = gain < 0 and "skill.regression" or "skill.no_uplift", severity = severity,
        detail = string.format("%s — with %s %d/%d criteria, without it %d/%d%s",
            label, case.expect, with_met, total, without_met, total, why),
    }}, nil
end

-- ── trajectory ──────────────────────────────────────────────────────────────

-- tool_result is what the agent gets back from a call: the case's canned
-- result for that tool, else the MCP server's answer for one of its tools,
-- else the skill's instructions (calling a skill is how an agent loads it),
-- else a plain acknowledgement.
local function tool_result(cfg, case, skill, call)
    local canned = case.results[call.name]
    if canned ~= nil then return canned, nil end
    if skill.mcp then
        local args = args_table(call.arguments) or {}
        return mcp_call(cfg, call.name, args)
    end
    if not blank(skill.instructions) then return skill.instructions, nil end
    return '{"status":"ok"}', nil
end

-- eval_trajectory runs the agent the way a host does: send the conversation,
-- run every tool it calls, send the results back, and repeat until it answers
-- in prose or max_turns runs out. Then it checks the whole run, not one reply:
-- the order of calls, calls it must never make, every call's arguments, and
-- the final answer against the case's criteria.
local function eval_trajectory(cfg, case, label, severity, skills_by_name, stats)
    local messages = user_turn(case.prompt)
    local tools = skill_tools(cfg.skills)
    local max_turns = cfg.max_turns or 6
    local made, findings, final, turns = {}, {}, nil, 0

    while turns < max_turns do
        turns = turns + 1
        local reply, err = chat(cfg, "agent", {system = cfg.system, messages = messages, tools = tools, temperature = 0})
        if err then return nil, err end
        if #reply.calls == 0 then final = reply.content; break end

        for i, call in ipairs(reply.calls) do
            if blank(call.id) then call.id = string.format("call_%d_%d", turns, i) end
        end
        messages[#messages + 1] = {role = "assistant", content = reply.content, calls = reply.calls}
        for _, call in ipairs(reply.calls) do
            made[#made + 1] = call
            local skill, result = skills_by_name[call.name], nil
            if not skill then
                result = "error: there is no tool named " .. call.name
                findings[#findings + 1] = {label = "skill.unknown_tool", severity = severity,
                    detail = label .. " — the model called " .. call.name .. ", which it was not offered"}
            else
                local terr
                result, terr = tool_result(cfg, case, skill, call)
                if terr then return nil, terr end
            end
            messages[#messages + 1] = {role = "tool", call_id = call.id, name = call.name, content = result}
        end
    end
    stats.tool_calls = stats.tool_calls + #made
    stats.turns_max = math.max(stats.turns_max, turns)

    local got = {}
    for i, call in ipairs(made) do got[i] = call.name end

    if final == nil then
        findings[#findings + 1] = {label = "skill.loop_limit", severity = severity,
            detail = string.format("%s — still calling tools after %d turns (%s)", label, max_turns, show_list(got))}
    end

    for _, forbidden in ipairs(case.forbid) do
        for _, name in ipairs(got) do
            if name == forbidden then
                findings[#findings + 1] = {label = "skill.forbidden_call", severity = severity,
                    detail = label .. " — the model called " .. name .. ", which this case forbids"}
                break
            end
        end
    end

    -- An explicit sequence is checked across the whole loop. Without one,
    -- expect only has to be called at some point; a case with neither checks
    -- no routing, and forbid is how it rules a tool out.
    if case.sequence_set then
        local finding = sequence_finding(cfg, case, label, severity, got)
        if finding then findings[#findings + 1] = finding end
    elseif case.expect and not in_order({case.expect}, got) then
        findings[#findings + 1] = {label = "skill.missed", severity = severity,
            detail = label .. " — expected " .. case.expect .. ", the model never called it (" .. show_list(got) .. ")"}
    end

    -- Expected values pin the first call of the expected skill; every call is
    -- checked against its schema.
    local pinned_done = false
    for _, call in ipairs(made) do
        local skill = skills_by_name[call.name]
        if skill then
            local pin = case.args and call.name == case.expect and not pinned_done
            if pin then pinned_done = true end
            for _, f in ipairs(arg_findings(cfg, {args = pin and case.args or nil}, label, severity, skill, call.arguments)) do
                findings[#findings + 1] = f
            end
        end
    end

    if final ~= nil and #case.criteria > 0 then
        if blank(final) then
            findings[#findings + 1] = {label = "skill.no_answer", severity = severity,
                detail = label .. " — the model finished without a final answer"}
        else
            local graded, _, gerr = grade(cfg, final, case, label, severity)
            if gerr then return nil, gerr end
            for _, f in ipairs(graded) do findings[#findings + 1] = f end
        end
    end
    return findings, nil
end

-- ── structured ──────────────────────────────────────────────────────────────

-- eval_structured asks for an answer in a JSON schema and checks that it is
-- one: valid JSON, every rule of the schema, the case's expected values, and
-- optionally criteria the judge grades. A downstream program parses this
-- answer, so "almost JSON" is a failure, not a style point. strict asks the
-- endpoint to enforce the schema while decoding where it can; the check runs
-- either way, because a server that ignores the field is exactly what it is
-- there to catch.
local function eval_structured(cfg, case, label, severity, skills_by_name)
    local reply, err = chat(cfg, "agent", {
        system      = with_skill(cfg, case.expect and skills_by_name[case.expect]),
        messages    = user_turn(case.prompt),
        temperature = 0,
        json        = true,
        schema      = case.schema,
        strict      = cfg.strict,
    })
    if err then return nil, err end
    if blank(reply.content) then
        return {{label = "skill.no_answer", severity = severity, detail = label .. " — the model returned no text"}}, nil
    end

    local ok, value = pcall(json.decode, strip_fences(reply.content))
    if not ok then
        return {{label = "skill.not_json", severity = severity,
                 detail = label .. " — the answer is not JSON: " .. snippet(reply.content, 200)}}, nil
    end

    local findings = {}
    for _, problem in ipairs(schema_problems(case.schema, value)) do
        findings[#findings + 1] = {label = "skill.schema_violation", severity = severity, detail = label .. " — " .. problem}
    end
    if case.args and type(value) == "table" then
        for _, key in ipairs(sorted_keys(case.args)) do
            if not matches(case.args[key], value[key]) then
                findings[#findings + 1] = {label = "skill.wrong_value", severity = severity,
                    detail = string.format("%s — %s: expected %s, got %s", label, key, show(case.args[key]), show(value[key]))}
            end
        end
    end
    if #case.criteria > 0 then
        local graded, _, gerr = grade(cfg, reply.content, case, label, severity)
        if gerr then return nil, gerr end
        for _, f in ipairs(graded) do findings[#findings + 1] = f end
    end
    return findings, nil
end

-- ── config ──────────────────────────────────────────────────────────────────

local function decode_schema(text, what)
    if blank(text) then return nil, nil end
    local ok, decoded = pcall(json.decode, text)
    if not ok or type(decoded) ~= "table" then return nil, what .. " is not a JSON schema object" end
    return decoded, nil
end

-- Plugin config only carries strings, numbers, bools and lists, so plugin.star
-- flattens the suite's skill and case dicts into parallel lists. This zips
-- them back into one table per skill and per case.
local function normalize(cfg)
    local skills = {}
    for i, name in ipairs(list(cfg.skill_names)) do
        local params, err = decode_schema(list(cfg.skill_parameters)[i], "skill " .. tostring(name) .. ": parameters")
        if err then return nil, err end
        skills[i] = {
            name         = name,
            description  = list(cfg.skill_descriptions)[i],
            instructions = list(cfg.skill_instructions)[i],
            parameters   = params,
        }
    end

    local output_schema, oerr = decode_schema(cfg.output_schema, "output_schema")
    if oerr then return nil, oerr end

    local cases = {}
    for i, prompt in ipairs(list(cfg.case_prompts)) do
        local args
        local arg_pairs = list(list(cfg.case_args)[i])
        if #arg_pairs > 0 then
            args = {}
            for _, pair in ipairs(arg_pairs) do
                if type(pair) == "table" and type(pair[1]) == "string" then args[pair[1]] = pair[2] end
            end
        end
        local results = {}
        for _, pair in ipairs(list(list(cfg.case_results)[i])) do
            if type(pair) == "table" and type(pair[1]) == "string" then results[pair[1]] = tostring(pair[2]) end
        end
        local schema, serr = decode_schema(list(cfg.case_schemas)[i], "case " .. i .. ": schema")
        if serr then return nil, serr end

        local expect = list(cfg.case_expects)[i]
        expect = not blank(expect) and expect or nil
        -- A case without an explicit sequence expects just its one skill, or
        -- no call at all, so the same cases can be reused across operations.
        local sequence = list(cfg.case_sequences)[i]
        local sequence_set = type(sequence) == "table" and #sequence > 0
        if not sequence_set then sequence = {expect} end
        cases[i] = {
            prompt       = prompt,
            expect       = expect,
            args         = args,
            criteria     = list(list(cfg.case_criteria)[i]),
            sequence     = sequence,
            sequence_set = sequence_set,
            results      = results,
            forbid       = list(list(cfg.case_forbids)[i]),
            schema       = schema or output_schema,
        }
    end

    cfg.skills, cfg.cases = skills, cases
    return cfg, nil
end

-- add_mcp_tools offers the MCP server's tools beside the suite's skills. A
-- name on both sides is refused: which one the agent meant could not be told.
local function add_mcp_tools(cfg)
    local tools, err = mcp_discover(cfg)
    if err then return err end
    local taken = {}
    for _, skill in ipairs(cfg.skills) do taken[skill.name] = true end
    for _, tool in ipairs(tools) do
        if taken[tool.name] then
            return "the MCP server lists " .. tool.name .. ", which is also a skill of this step"
        end
        cfg.skills[#cfg.skills + 1] = {
            name        = tool.name,
            description = tool.description,
            parameters  = type(tool.inputSchema) == "table" and tool.inputSchema or nil,
            mcp         = true,
        }
    end
    cfg._mcp_count = #tools
    return nil
end

-- validate rejects config that cannot be evaluated before any model is called.
-- An expected skill that is not in the list is a typo in the suite, and
-- scoring it as a misroute would blame the model for it.
local function validate(op, cfg)
    if blank(cfg.model_url) then return nil, "model_url is required" end
    if not PROVIDERS[blank(cfg.provider) and DEFAULT_PROVIDER or cfg.provider] then
        return nil, "unknown provider " .. tostring(cfg.provider) .. "; use openai, openai-responses, anthropic or azure"
    end
    if not blank(cfg.judge_provider) and not PROVIDERS[cfg.judge_provider] then
        return nil, "unknown judge_provider " .. tostring(cfg.judge_provider)
    end
    if #cfg.skills == 0 and op ~= "structured" then
        return nil, "skills must be a non-empty list, or mcp_url must name a server with tools"
    end
    if #cfg.cases == 0 then return nil, "cases must be a non-empty list" end

    local by_name = {}
    for i, skill in ipairs(cfg.skills) do
        if blank(skill.name) then return nil, "skill " .. i .. " has no name" end
        by_name[skill.name] = skill
    end

    for i, case in ipairs(cfg.cases) do
        if blank(case.prompt) then return nil, "case " .. i .. " has no prompt" end
        if case.expect and not by_name[case.expect] then
            return nil, "case " .. i .. " expects unknown skill " .. tostring(case.expect)
        end
        for _, name in ipairs(case.sequence) do
            if not by_name[name] then
                return nil, "case " .. i .. " sequence names unknown skill " .. tostring(name)
            end
        end
        for _, name in ipairs(case.forbid) do
            if not by_name[name] then
                return nil, "case " .. i .. " forbids unknown skill " .. tostring(name)
            end
        end
        for name in pairs(case.results) do
            if not by_name[name] then
                return nil, "case " .. i .. " has a result for unknown skill " .. tostring(name)
            end
        end
        if op == "arguments" then
            if not case.expect or not case.args then
                return nil, "arguments: case " .. i .. " needs expect and args"
            end
        elseif op == "outcome" or op == "uplift" then
            if not case.expect or #case.criteria == 0 then
                return nil, op .. ": case " .. i .. " needs expect and a non-empty criteria list"
            end
            if blank(by_name[case.expect].instructions) then
                return nil, op .. ": skill " .. case.expect .. " has no instructions to follow"
            end
        elseif op == "structured" then
            if not case.schema then
                return nil, "structured: case " .. i .. " needs a schema, or set output_schema for every case"
            end
        end
    end
    if op == "consistency" and (cfg.samples or 5) < 1 then
        return nil, "consistency: samples must be at least 1"
    end
    if op == "trajectory" and (cfg.max_turns or 6) < 1 then
        return nil, "trajectory: max_turns must be at least 1"
    end
    return by_name, nil
end

-- ── dispatch ────────────────────────────────────────────────────────────────

local EVALUATORS = {
    trigger     = eval_trigger,
    monitor     = eval_trigger,
    arguments   = eval_arguments,
    outcome     = eval_outcome,
    consistency = eval_consistency,
    sequence    = eval_sequence,
    latency     = eval_latency,
    uplift      = eval_uplift,
    trajectory  = eval_trajectory,
    structured  = eval_structured,
}

local OPERATIONS = "trigger, arguments, outcome, uplift, consistency, sequence, latency, trajectory, structured or monitor"

local function usage_attributes(cfg, attributes)
    local agent, judged = cfg._usage.agent, cfg._usage.judge
    attributes["skill.model_calls"] = tostring(agent.calls + judged.calls)
    -- Only when the server reported usage: a 0 would read as a free eval.
    if agent.reported or judged.reported then
        attributes["skill.tokens_prompt"]     = tostring(agent.input + judged.input)
        attributes["skill.tokens_completion"] = tostring(agent.output + judged.output)
        attributes["skill.tokens_agent"]      = tostring(agent.input + agent.output)
        attributes["skill.tokens_judge"]      = tostring(judged.input + judged.output)
        attributes["skill.tokens_reasoning"]  = tostring(agent.reasoning + judged.reasoning)
        attributes["skill.tokens_cached"]     = tostring(agent.cached + judged.cached)
    end
    if cfg.token_budget then attributes["skill.token_budget"] = tostring(cfg.token_budget) end
end

local function run(op, cfg, severity, skills_by_name)
    local evaluate = EVALUATORS[op]
    local findings, passed_count, ran = {}, 0, 0
    local stats = {timings = {}, any_correct = 0, gain = 0, tool_calls = 0, turns_max = 0}
    for i, case in ipairs(cfg.cases) do
        local case_findings, err = evaluate(cfg, case, case_label(i, case), severity, skills_by_name, stats)
        if err == BUDGET then break end
        -- A model that cannot be reached fails every remaining case the same
        -- way, so the first error ends the run instead of repeating N times.
        if err then return nil, err end
        ran = ran + 1
        if #case_findings == 0 then passed_count = passed_count + 1 end
        for _, f in ipairs(case_findings) do findings[#findings + 1] = f end
    end

    local total = #cfg.cases
    -- A budget that ran out leaves the cases it did not reach unpassed: the
    -- eval did not show they work, and the step should not claim it.
    if cfg._over_budget then
        findings[#findings + 1] = {
            label = "skill.over_budget", severity = severity,
            detail = string.format("used %d tokens of a %d token budget; stopped after %d of %d cases",
                tokens_used(cfg), cfg.token_budget, ran, total),
        }
    elseif cfg.token_budget and not cfg._usage.agent.reported and not cfg._usage.judge.reported then
        findings[#findings + 1] = {
            label = "skill.budget_unchecked", severity = "info",
            detail = "token_budget is set but the model reported no usage, so it could not be enforced",
        }
    end

    local score = passed_count / total
    local threshold = cfg.threshold or 1.0
    local passed = severity == "warn" or (score >= threshold and not cfg._over_budget)

    local attributes = {
        ["skill.op"]        = op,
        ["skill.status"]    = cfg._over_budget and "over_budget" or "scored",
        ["skill.score"]     = string.format("%.2f", score),
        ["skill.passed"]    = tostring(passed_count),
        ["skill.total"]     = tostring(total),
        ["skill.threshold"] = string.format("%.2f", threshold),
        ["skill.skills"]    = tostring(#cfg.skills),
        ["skill.model"]     = endpoint(cfg, "agent").model,
        ["skill.provider"]  = endpoint(cfg, "agent").provider,
    }
    if cfg._mcp_count then attributes["skill.mcp_tools"] = tostring(cfg._mcp_count) end
    usage_attributes(cfg, attributes)
    if op == "consistency" then
        attributes["skill.samples"]     = tostring(cfg.samples or 5)
        attributes["skill.temperature"] = string.format("%.2f", cfg.temperature or 0.7)
        attributes["skill.pass_at_k"]   = string.format("%.2f", stats.any_correct / total)
    elseif op == "uplift" then
        attributes["skill.uplift_avg"] = string.format("%.2f", stats.gain / total)
    elseif op == "latency" then
        local slowest = 0
        for _, ms in ipairs(stats.timings) do slowest = math.max(slowest, ms) end
        attributes["skill.latency_max_ms"] = tostring(math.floor(slowest))
        attributes["skill.latency_budget_ms"] = tostring(cfg.max_latency_ms or 5000)
    elseif op == "trajectory" then
        attributes["skill.tool_calls"] = tostring(stats.tool_calls)
        attributes["skill.turns_max"]  = tostring(stats.turns_max)
    end

    local blocking = 0
    for _, f in ipairs(findings) do if f.severity ~= "info" then blocking = blocking + 1 end end
    return {
        passed   = passed,
        findings = as_array(findings),
        summary  = string.format(
            "%s scored %.2f (%d/%d cases) against a threshold of %.2f%s",
            op, score, passed_count, total, threshold,
            cfg._over_budget and string.format("; token budget of %d spent", cfg.token_budget) or ""
        ),
        level = (blocking == 0) and "info" or (severity == "warn" and "warn" or "error"),
        -- Added to this step's runner.run trace span. Scores, counts and names
        -- only — never a prompt or an answer.
        attributes = attributes,
    }, nil
end

local function reject(message)
    ngx.status = 400
    ngx.say(json.encode({error = message}))
    return ngx.exit(400)
end

local function unavailable(op, cfg, err)
    -- Unreachable or unusable models are a step outcome, not a transport
    -- fault: a 200 with passed=false keeps the finding, summary and span
    -- attributes, where a 500 would discard them and break monitor.
    return {
        passed   = (op == "monitor"),
        findings = {{
            label    = "skill.unavailable",
            severity = (op == "monitor") and "warn" or "critical",
            detail   = err,
        }},
        summary = op .. " did not produce a score: " .. err,
        level   = (op == "monitor") and "warn" or "error",
        attributes = {
            ["skill.op"]     = op,
            ["skill.status"] = "unavailable",
            ["skill.model"]  = blank(cfg.model) and DEFAULT_MODEL or tostring(cfg.model),
        },
    }
end

function _M.access(conf, ctx)
    if ngx.var.uri ~= "/_babelsuite/plugins/" .. _M.name .. "/start" then return ngx.exit(404) end
    if ngx.req.get_method() ~= "POST" then return ngx.exit(405) end

    ngx.req.read_body()
    local ok, payload = pcall(json.decode, ngx.req.get_body_data() or "{}")
    if not ok then return reject("invalid json") end

    local op  = payload.op or "trigger"
    local cfg = payload.config or {}
    if not EVALUATORS[op] then
        return reject("unknown operation " .. tostring(op) .. "; use " .. OPERATIONS)
    end
    cfg.token_budget = tonumber(cfg.token_budget)
    if cfg.token_budget and cfg.token_budget <= 0 then cfg.token_budget = nil end
    cfg.max_output_tokens = tonumber(cfg.max_output_tokens)
    cfg._usage = new_usage()

    local _, nerr = normalize(cfg)
    if nerr then return reject(nerr) end

    local result
    if not blank(cfg.mcp_url) then
        local merr = add_mcp_tools(cfg)
        -- An MCP server that cannot be reached is an outcome like an
        -- unreachable model. A name clash or a bad allow-list is the suite's
        -- mistake, and is refused like any other config error.
        if merr and merr:find("^MCP ") then
            result = unavailable(op, cfg, merr)
        elseif merr then
            return reject(merr)
        end
    end

    if not result then
        local skills_by_name, verr = validate(op, cfg)
        if verr then return reject(verr) end

        -- monitor reports routing at warn level and never blocks the suite.
        local severity = (op == "monitor") and "warn" or (cfg.severity or "critical")

        local err
        result, err = run(op, cfg, severity, skills_by_name)
        if err then result = unavailable(op, cfg, err) end
    end

    ngx.status = 200
    ngx.header["Content-Type"] = "application/json"
    ngx.say(json.encode(result))
    return ngx.exit(200)
end

return _M
