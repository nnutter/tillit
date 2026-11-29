import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import extension from "../index.ts";

const PENDING_STACK = "b".repeat(40);

function harness(t) {
	const cwd = mkdtempSync(join(tmpdir(), "pi-tillit-feedback-"));
	t.after(() => rmSync(cwd, { recursive: true, force: true }));
	const git = (...args) => execFileSync("git", args, { cwd, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] }).trimEnd();
	git("init", "--initial-branch=feature");
	git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-m", "Feature");
	const tip = git("rev-parse", "HEAD");
	const report = (overrides = {}) => JSON.stringify({
		version: 1,
		branch: "feature",
		tip,
		commits: [
			{ commit: tip, validation: "failed", evidence: { output: "Untrusted validator text" } },
			{ commit: PENDING_STACK, validation: "pending" },
		],
		...overrides,
	});
	const handlers = new Map();
	let stdout = report();
	extension({
		on: (event, handler) => handlers.set(event, handler),
		async exec(command, args, opts) {
			assert.equal(opts.cwd, cwd);
			if (command === "git") {
				const result = execFileSync(command, args, { ...opts, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] });
				return { code: 0, stdout: result };
			}
			assert.equal(command, "tillit");
			assert.deepEqual(args, ["feedback", "--json"]);
			return { code: 0, stdout };
		},
	});
	const messages = [
		{ role: "system", content: "Base prompt", timestamp: 1 },
		{ role: "system", sections: { other: "Another extension" }, toolsAdded: [{ name: "bash" }], timestamp: 2 },
		{ role: "user", content: "Implement the feature", timestamp: 3 },
	];
	return {
		cwd, git, tip, messages, report,
		setReport(value) { stdout = value; },
		startPrompt: () => handlers.get("before_agent_start")(),
		request: (outgoing = messages) => handlers.get("context_with_system")({ messages: outgoing }, { cwd }),
	};
}

test("prioritizes failed stacks in outgoing context without changing saved messages or tool declarations", async (t) => {
	const h = harness(t);
	const original = structuredClone(h.messages);
	const { messages } = await h.request();
	const system = messages[1];
	assert.match(system.sections["tillit-feedback"], new RegExp(h.tip));
	assert.match(system.sections["tillit-feedback"], /before starting another change/);
	assert.doesNotMatch(system.sections["tillit-feedback"], new RegExp(`${PENDING_STACK}|Untrusted validator text`));
	assert.equal(system.sections.other, "Another extension");
	assert.deepEqual(system.toolsAdded, original[1].toolsAdded);
	assert.deepEqual(messages.filter((message) => message.role !== "system"), [original[2]]);
	assert.deepEqual(h.messages, original);
});

test("waits for a clean checkout and does not use feedback from a previous tip", async (t) => {
	const h = harness(t);
	writeFileSync(join(h.cwd, "new.txt"), "work in progress");
	assert.equal(await h.request(), undefined);
	h.git("add", "new.txt");
	assert.equal(await h.request(), undefined);
	h.git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "Finish change");
	assert.equal(await h.request(), undefined);
	const tip = h.git("rev-parse", "HEAD");
	h.setReport(h.report({ tip }));
	h.startPrompt();
	assert.match((await h.request()).messages[1].sections["tillit-feedback"], new RegExp(h.tip));
});

test("does not interrupt an in-progress Git operation even with clean porcelain output", async (t) => {
	const h = harness(t);
	const marker = join(h.cwd, ".git", "BISECT_START");
	writeFileSync(marker, "feature\n");
	assert.equal(await h.request(), undefined);
	rmSync(marker);
	assert.ok(await h.request());
});

test("does not send branch-wide feedback to a directory specialist", async (t) => {
	const h = harness(t);
	const messages = structuredClone(h.messages);
	messages[1].sections.specialist = "You are a directory specialist.";
	assert.equal(await h.request(messages), undefined);
	assert.ok(await h.request());
});

test("checks again when validation is still pending and HEAD does not change", async (t) => {
	t.mock.timers.enable({ apis: ["Date"], now: 0 });
	const h = harness(t);
	h.setReport(h.report({ commits: [{ commit: h.tip, validation: "running" }] }));
	assert.equal(await h.request(), undefined);
	h.setReport(h.report());
	t.mock.timers.tick(4_000);
	assert.ok(await h.request());
});
