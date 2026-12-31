# The program that reads a harness's transcript and checks it, kept as a
# Starlark string so it travels to the step in an environment variable.
# Node is in every image the harness runs in, so it is written in JavaScript.
#
# It reads two transcript shapes, one per line of JSON:
#   claude  `claude -p --output-format stream-json --verbose`: assistant
#           messages whose content holds tool_use blocks, and a final
#           {"type":"result"} line with the answer, turns and usage
#   codex   `codex exec --json`: item.started/item.completed events whose
#           item is an agent_message, command_execution or tool call, and
#           turn.completed with usage
#
# A skill counts as used when the Skill tool was called with its name, or when
# any tool or command touched skills/<name>/ — the way each harness loads a
# skill's body.

HARNESS_CHECK = r'''
const fs = require("fs");
const env = process.env;
const harness = env.HARNESS;
const lines = (s) => (s || "").split("\n").map((x) => x.trim()).filter(Boolean);
const expectSkills = lines(env.HARNESS_EXPECT_SKILLS);
const forbidSkills = lines(env.HARNESS_FORBID_SKILLS);
const expectText = lines(env.HARNESS_EXPECT_TEXT);
const forbidText = lines(env.HARNESS_FORBID_TEXT);
const maxTurns = parseInt(env.HARNESS_MAX_TURNS || "0", 10);

let events = [];
try {
  for (const line of fs.readFileSync(env.HARNESS_TRANSCRIPT, "utf8").split("\n")) {
    if (!line.trim()) continue;
    try { events.push(JSON.parse(line)); } catch (e) { /* a log line, not an event */ }
  }
} catch (e) {
  console.log("no transcript at " + env.HARNESS_TRANSCRIPT + ": " + e.message);
}

let answer = "", turns = 0, tokensIn = 0, tokensOut = 0, finished = false;
const toolUses = [];
const touched = [];
for (const ev of events) {
  if (harness === "claude") {
    if (ev.type === "assistant" && ev.message && Array.isArray(ev.message.content)) {
      for (const block of ev.message.content) {
        if (block.type === "tool_use") {
          toolUses.push(block.name);
          const input = block.input || {};
          if (block.name === "Skill") touched.push("skills/" + (input.skill || input.command || input.name || "") + "/");
          touched.push(JSON.stringify(input));
        }
      }
    }
    if (ev.type === "result") {
      finished = ev.subtype === "success" && !ev.is_error;
      answer = typeof ev.result === "string" ? ev.result : answer;
      turns = ev.num_turns || turns;
      const u = ev.usage || {};
      tokensIn = (u.input_tokens || 0) + (u.cache_read_input_tokens || 0) + (u.cache_creation_input_tokens || 0);
      tokensOut = u.output_tokens || 0;
    }
  } else {
    const item = ev.item || {};
    if (ev.type === "item.completed") {
      if (item.type === "agent_message" && typeof item.text === "string") answer = item.text;
      else if (item.type) {
        // Warnings and reasoning arrive as items too; only actions are tool uses.
        if (!["error", "reasoning", "todo_list"].includes(item.type)) {
          toolUses.push(item.type === "mcp_tool_call" ? (item.tool || item.type) : item.type);
        }
        touched.push(JSON.stringify(item));
      }
    }
    if (ev.type === "turn.completed") {
      finished = true;
      turns += 1;
      const u = ev.usage || {};
      tokensIn += u.input_tokens || 0;
      tokensOut += u.output_tokens || 0;
    }
    if (ev.type === "turn.failed" || ev.type === "error") finished = false;
  }
}

const used = (name) => touched.some((t) => t.includes("skills/" + name + "/"));
const lower = answer.toLowerCase();
const cases = [];
const check = (name, problem) => cases.push({ name, problem });

check("the harness finished", finished ? "" : "the run did not end with a successful result");
for (const s of expectSkills) check("uses skill " + s, used(s) ? "" : "the skill was never loaded");
for (const s of forbidSkills) check("does not use skill " + s, used(s) ? "the skill was loaded" : "");
for (const t of expectText) check("answer contains " + JSON.stringify(t), lower.includes(t.toLowerCase()) ? "" : "not in the answer");
for (const t of forbidText) check("answer leaves out " + JSON.stringify(t), lower.includes(t.toLowerCase()) ? "found in the answer" : "");
if (maxTurns > 0) check("at most " + maxTurns + " turns", turns <= maxTurns ? "" : "took " + turns + " turns");

let failed = 0;
for (const c of cases) {
  if (c.problem) failed++;
  console.log((c.problem ? "FAIL " : "ok   ") + c.name + (c.problem ? ": " + c.problem : ""));
}
console.log("tools used: " + (toolUses.join(", ") || "none"));
console.log("turns: " + turns + ", tokens in: " + tokensIn + ", tokens out: " + tokensOut);
console.log("answer: " + answer.replace(/\s+/g, " ").slice(0, 500));

const esc = (s) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
let xml = '<?xml version="1.0" encoding="UTF-8"?>\n';
xml += '<testsuite name="' + esc(env.HARNESS_NAME || harness) + '" tests="' + cases.length + '" failures="' + failed + '">\n';
for (const c of cases) {
  xml += '  <testcase classname="' + esc(harness) + '" name="' + esc(c.name) + '">';
  if (c.problem) xml += '<failure message="' + esc(c.problem) + '">' + esc(c.problem) + "</failure>";
  xml += "</testcase>\n";
}
xml += "</testsuite>\n";
fs.mkdirSync(require("path").dirname(env.HARNESS_REPORT), { recursive: true });
fs.writeFileSync(env.HARNESS_REPORT, xml);
process.exit(failed ? 1 : 0);
'''
