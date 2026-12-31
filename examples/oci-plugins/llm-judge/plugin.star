load("@babelsuite/runtime", "plugin")

_ref = plugin("llm-judge")

# The text to grade is output=, else the answer of the A2A agent at
# agent_url= to prompt=, else the body of target=. Every operation also takes,
# through **kw: provider, token_budget, max_output_tokens and agent_api_key.

def judge(name, criteria, model_url, output = "", target = "", agent_url = "", prompt = "",
          model = "gpt-4o-mini",
          api_key = "", threshold = 1.0, timeout_ms = 30000, severity = "critical",
          structured = True, after = [], **kw):
    return _ref.judge(
        name       = name,
        after      = after,
        criteria   = criteria,
        model_url  = model_url,
        output     = output,
        target     = target,
        agent_url  = agent_url,
        prompt     = prompt,
        model      = model,
        api_key    = api_key,
        threshold  = threshold,
        timeout_ms = timeout_ms,
        severity   = severity,
        structured = structured,
        **kw,
    )

def monitor(name, criteria, model_url, output = "", target = "", agent_url = "", prompt = "",
            model = "gpt-4o-mini",
            api_key = "", threshold = 1.0, timeout_ms = 30000,
            structured = True, after = [], **kw):
    return _ref.monitor(
        name       = name,
        after      = after,
        criteria   = criteria,
        model_url  = model_url,
        output     = output,
        target     = target,
        agent_url  = agent_url,
        prompt     = prompt,
        model      = model,
        api_key    = api_key,
        threshold  = threshold,
        timeout_ms = timeout_ms,
        structured = structured,
        **kw,
    )

def consistency(name, criteria, model_url, output = "", target = "", agent_url = "", prompt = "",
                model = "gpt-4o-mini",
                api_key = "", rounds = 3, max_spread = 0.0, timeout_ms = 30000,
                severity = "critical", structured = True, after = [], **kw):
    return _ref.consistency(
        name       = name,
        after      = after,
        criteria   = criteria,
        model_url  = model_url,
        output     = output,
        target     = target,
        agent_url  = agent_url,
        prompt     = prompt,
        model      = model,
        api_key    = api_key,
        rounds     = rounds,
        max_spread = max_spread,
        timeout_ms = timeout_ms,
        severity   = severity,
        structured = structured,
        **kw,
    )

def compare(name, criteria, model_url, output_a, output_b, prefer = "a",
            model = "gpt-4o-mini", api_key = "", timeout_ms = 30000,
            severity = "critical", structured = True, after = [], **kw):
    return _ref.compare(
        name       = name,
        after      = after,
        criteria   = criteria,
        model_url  = model_url,
        output_a   = output_a,
        output_b   = output_b,
        prefer     = prefer,
        model      = model,
        api_key    = api_key,
        timeout_ms = timeout_ms,
        severity   = severity,
        structured = structured,
        **kw,
    )

# conforms checks that the text is JSON matching output_schema (a JSON schema
# as a string). It calls no model unless criteria are listed as well.
def conforms(name, output_schema, output = "", target = "", agent_url = "", prompt = "",
             criteria = [], model_url = "", model = "gpt-4o-mini", api_key = "",
             timeout_ms = 30000, severity = "critical", structured = True,
             after = [], **kw):
    return _ref.conforms(
        name          = name,
        after         = after,
        output_schema = output_schema,
        output        = output,
        target        = target,
        agent_url     = agent_url,
        prompt        = prompt,
        criteria      = criteria,
        model_url     = model_url,
        model         = model,
        api_key       = api_key,
        timeout_ms    = timeout_ms,
        severity      = severity,
        structured    = structured,
        **kw,
    )
