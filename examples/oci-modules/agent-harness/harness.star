load("@babelsuite/runtime", "test")
load("_check.star", "HARNESS_CHECK")

HARNESS_IMAGE = "node:22-slim"

# Where each harness discovers skills: one folder per skill holding SKILL.md
# and any files it refers to. The user-level folder, so the skills do not land
# in the run's shared workspace.
_SKILL_DIRS = {
    "claude": "$HOME/.claude/skills",
    "codex":  "$HOME/.codex/skills",
}

_PACKAGES = {
    "claude": "@anthropic-ai/claude-code",
    "codex":  "@openai/codex",
}

_NAME_CHARS = "abcdefghijklmnopqrstuvwxyz0123456789-"

def _quote(s):
    return "'" + s.replace("'", "'\\''") + "'"

def _yaml_string(s):
    return '"' + s.replace("\\", "\\\\").replace('"', '\\"').replace("\n", " ") + '"'

def _check_skill(i, skill):
    what = "skill " + str(i)
    if type(skill) != "dict":
        fail(what + " must be a dict with name, description and instructions")
    for key in skill:
        if key not in ["name", "description", "instructions", "files"]:
            fail(what + " has an unknown key " + repr(key) + "; use name, description, instructions, files")
    name = skill.get("name", "")
    if not name or len(name) > 64 or [c for c in name.elems() if c not in _NAME_CHARS]:
        fail(what + ": name must be 1-64 lowercase letters, digits and hyphens, got " + repr(name))
    if not skill.get("description"):
        fail(what + " (" + name + ") needs a description: it is what the agent decides by")
    for path in skill.get("files", {}):
        if path.startswith("/") or ".." in path.split("/") or path == "SKILL.md":
            fail(what + " (" + name + "): file path " + repr(path) + " must stay inside the skill folder")

def _skill_md(skill):
    return "\n".join([
        "---",
        "name: " + skill["name"],
        "description: " + _yaml_string(skill["description"]),
        "---",
        "",
        skill.get("instructions", ""),
        "",
    ])

# _install_skills writes every skill into the harness's discovery folder. Each
# file's text travels in its own environment variable and printf writes it, so
# no quoting of the text is needed anywhere.
def _install_skills(harness, skills, env):
    root = _SKILL_DIRS[harness]
    commands = []
    for i, skill in enumerate(skills):
        _check_skill(i, skill)
        prefix = "HARNESS_SKILL_" + str(i)
        folder = root + "/" + skill["name"]
        env[prefix] = _skill_md(skill)
        commands.append('mkdir -p "' + folder + '" && printf "%s" "$' + prefix + '" > "' + folder + '/SKILL.md"')
        for j, path in enumerate(sorted(skill.get("files", {}).keys())):
            var = prefix + "_FILE_" + str(j)
            env[var] = skill["files"][path]
            target = folder + "/" + path
            commands.append('mkdir -p "$(dirname "' + target + '")" && printf "%s" "$' + var + '" > "' + target + '"')
    return commands

def _harness_step(harness, name, prompt, skills, run, expect_skills, forbid_skills,
                  expect_text, forbid_text, max_turns, timeout_s, version, image, install, env, after):
    if not prompt:
        fail(harness + ": prompt is required")
    step = utils.sanitize(name)
    transcript = "reports/" + step + ".jsonl"
    report = "reports/" + step + ".xml"
    step_env = {
        "HARNESS":               harness,
        "HARNESS_NAME":          step,
        "HARNESS_PROMPT":        prompt,
        "HARNESS_TRANSCRIPT":    transcript,
        "HARNESS_REPORT":        report,
        "HARNESS_CHECK":         HARNESS_CHECK,
        "HARNESS_EXPECT_SKILLS": "\n".join(expect_skills),
        "HARNESS_FORBID_SKILLS": "\n".join(forbid_skills),
        "HARNESS_EXPECT_TEXT":   "\n".join(expect_text),
        "HARNESS_FORBID_TEXT":   "\n".join(forbid_text),
        "HARNESS_MAX_TURNS":     str(max_turns),
    }
    commands = ["mkdir -p reports"]
    if install:
        commands.append("npm install -g --silent --no-fund --no-audit " + _PACKAGES[harness] + "@" + version)
    commands.extend(_install_skills(harness, skills, step_env))
    # The harness's own exit status is not the verdict: the check reads the
    # transcript and says what went wrong, which a bare exit code cannot. The
    # time limit is there because a harness that cannot reach its model
    # retries for a long time rather than failing; stdin is closed because
    # Codex otherwise waits on it for more input.
    commands.append("timeout " + str(timeout_s) + " " + run + ' < /dev/null > "' + transcript + '" || echo "the harness exited with status $? (124 is the time limit)"')
    commands.append('exec node -e "$HARNESS_CHECK"')

    node = test.run(
        name     = step,
        image    = image,
        env      = utils.merge(step_env, env),
        commands = commands,
        after    = after,
    )
    node.export(report, name = step, format = "junit", on = "always")
    node.export(transcript, name = step + "-transcript", on = "always")
    return node

def claude_code(name, prompt, skills = [], expect_skills = [], forbid_skills = [],
                expect_text = [], forbid_text = [], max_turns = 0, model = "",
                base_url = "", api_key = "",
                allowed_tools = ["Skill", "Read", "Glob", "Grep"], extra_args = [],
                timeout_s = 600, version = "latest", image = HARNESS_IMAGE, install = True,
                env = {}, after = []):
    """Runs Claude Code headless on one prompt, with the given skills installed
    in ~/.claude/skills, and checks its transcript: the skills it loaded or must
    not load, text the answer must hold or leave out, and its turn count.

    The API key comes from ANTHROPIC_API_KEY in the step's environment (a
    profile secret), or from api_key=. base_url= points the harness at another
    endpoint, such as a mock-model server.
    """
    extra = {"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1"}
    if base_url:
        extra["ANTHROPIC_BASE_URL"] = base_url
    if api_key:
        extra["ANTHROPIC_API_KEY"] = api_key
    run = 'claude -p "$HARNESS_PROMPT" --output-format stream-json --verbose'
    if allowed_tools:
        run += " --allowedTools " + _quote(",".join(allowed_tools))
    if model:
        run += " --model " + _quote(model)
    if max_turns:
        run += " --max-turns " + str(max_turns)
    for arg in extra_args:
        run += " " + _quote(arg)
    return _harness_step("claude", name, prompt, skills, run, expect_skills, forbid_skills,
                         expect_text, forbid_text, max_turns, timeout_s, version, image, install,
                         utils.merge(extra, env), after)

def codex(name, prompt, skills = [], expect_skills = [], forbid_skills = [],
          expect_text = [], forbid_text = [], max_turns = 0, model = "",
          base_url = "", api_key = "", wire_api = "responses", sandbox = "read-only",
          extra_args = [], timeout_s = 600, version = "latest", image = HARNESS_IMAGE,
          install = True, env = {}, after = []):
    """Runs the Codex CLI non-interactively (codex exec) on one prompt, with the
    given skills installed in ~/.codex/skills, and checks its transcript the
    same way claude_code does.

    The API key comes from OPENAI_API_KEY (or CODEX_API_KEY) in the step's
    environment, or from api_key=. base_url= points Codex at another endpoint
    through a model provider of its own (Codex does not read OPENAI_BASE_URL);
    wire_api says which API that endpoint speaks, "responses" or "chat".
    """
    extra = {}
    if api_key:
        extra["OPENAI_API_KEY"] = api_key
        extra["CODEX_API_KEY"] = api_key
    run = "codex exec --json --skip-git-repo-check --sandbox " + _quote(sandbox)
    if base_url:
        if wire_api not in ["responses", "chat"]:
            fail("codex: wire_api must be responses or chat, got " + repr(wire_api))
        provider = '{name="babelsuite", base_url="' + base_url + '", env_key="OPENAI_API_KEY", wire_api="' + wire_api + '"}'
        run += " -c model_provider=babelsuite -c " + _quote("model_providers.babelsuite=" + provider)
    if model:
        run += " --model " + _quote(model)
    for arg in extra_args:
        run += " " + _quote(arg)
    run += ' "$HARNESS_PROMPT"'
    return _harness_step("codex", name, prompt, skills, run, expect_skills, forbid_skills,
                         expect_text, forbid_text, max_turns, timeout_s, version, image, install,
                         utils.merge(extra, env), after)
