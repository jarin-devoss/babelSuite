package suites

import (
	"strings"
	"testing"
)

func TestAgentHarnessModuleInstallsSkillsAndChecksTheTranscript(t *testing.T) {
	suiteStar := `
load("@babelsuite/agent-harness", "claude_code", "codex")

claude = claude_code(
    name          = "refund-agent",
    prompt        = "Order 1001 arrived smashed. Sort it out.",
    skills        = [{
        "name":         "refund-policy",
        "description":  "How refunds work: when to refund, what to say.",
        "instructions": "Refunds reach the card in 5 business days.",
        "files":        {"reference/policy.md": "Keep the item."},
    }],
    expect_skills = ["refund-policy"],
    expect_text   = ["5 business days"],
    base_url      = "http://fake-llm:8080",
    api_key       = "mock",
)
cx = codex(name = "refund-codex", prompt = "Refund order 1001.", skills = [], after = [claude])
`
	nodes, err := evalStarlarkTopology(suiteStar, moduleResolver(t, "agent-harness"))
	if err != nil {
		t.Fatalf("evalStarlarkTopology: %v", err)
	}
	byName := map[string]rawTopologyNode{}
	for _, n := range nodes {
		byName[n.Name] = n
	}
	claude, ok := byName["refund-agent"]
	if !ok {
		t.Fatalf("no refund-agent step; nodes: %v", nodeNames(nodes))
	}
	script := strings.Join(claude.Commands, "\n")
	for _, want := range []string{
		"@anthropic-ai/claude-code@latest",
		`$HOME/.claude/skills/refund-policy/SKILL.md`,
		`$HOME/.claude/skills/refund-policy/reference/policy.md`,
		"--output-format stream-json",
		`exec node -e "$HARNESS_CHECK"`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("commands do not contain %q:\n%s", want, script)
		}
	}
	if md := claude.Env["HARNESS_SKILL_0"]; !strings.HasPrefix(md, "---\nname: refund-policy\ndescription: \"How refunds work: when to refund, what to say.\"\n---") {
		t.Errorf("SKILL.md = %q, want YAML front matter with the name and a quoted description", md)
	}
	if claude.Env["ANTHROPIC_BASE_URL"] != "http://fake-llm:8080" || claude.Env["HARNESS_EXPECT_SKILLS"] != "refund-policy" {
		t.Errorf("env = %v", claude.Env)
	}
	if len(claude.Exports) != 2 || claude.Exports[0].Format != "junit" {
		t.Errorf("exports = %+v, want a junit report and the transcript", claude.Exports)
	}
	if script := strings.Join(byName["refund-codex"].Commands, "\n"); !strings.Contains(script, "codex exec --json") {
		t.Errorf("codex commands = %s", script)
	}
}

func TestAgentHarnessModuleRefusesABadSkillName(t *testing.T) {
	suiteStar := `
load("@babelsuite/agent-harness", "claude_code")
step = claude_code(name = "a", prompt = "p", skills = [{"name": "Refund Policy", "description": "d"}])
`
	_, err := evalStarlarkTopology(suiteStar, moduleResolver(t, "agent-harness"))
	if err == nil || !strings.Contains(err.Error(), "lowercase letters, digits and hyphens") {
		t.Fatalf("err = %v, want a refusal of the skill name", err)
	}
}
