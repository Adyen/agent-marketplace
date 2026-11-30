import assert from "node:assert/strict";
import { after, before } from "node:test";

import { defineFixture, locate, step, waitForExit } from "./helpers.js";

// spec: tui-rendering/undescribed-mcp-server-renders-a-secret-safe-summary-in-detail
const journey = defineFixture("mcp-detail-summary", ["tui"], 80, 24, { mcpDetail: true });
before(journey.setup);
after(journey.cleanup);

journey.test("MCP details show a safe endpoint or command summary", async (terminal) => {
  await step("settled fixture baseline", () => {}, async () => {
    await locate(terminal, "~ in sync").unique().expect();
  });

  await step("select the remote MCP server", () => terminal.write("/remote-summary\r"), async () => {
    await locate(terminal, /Name:\s+remote-summary/).unique().expect();
    await locate(terminal, "Remote MCP server:").expect();
    await locate(terminal, "example.invalid/mcp").expect();
    for (const secret of [
      "https://user:",
      "synthetic-url-password",
      "synthetic-query-secret",
      "synthetic-fragment",
      "synthetic-header-secret",
      "synthetic-oauth-secret",
    ]) {
      await locate(terminal, secret).expect({ not: true });
    }
  });

  await step("clear the remote search", () => terminal.write("\u001b"), async () => {
    await locate(terminal, "/ remote-summary").expect({ not: true });
    await locate(terminal, "~ in sync").unique().expect();
  });

  await step("select the stdio MCP server", () => terminal.write("/stdio-summary\r"), async () => {
    await locate(terminal, /Name:\s+stdio-summary/).unique().expect();
    await locate(terminal, "Command: npx").expect();
    for (const hidden of [
      "mcp-tools",
      "--synthetic-standalone-flag",
      "@org/mcp-server",
      "--token",
      "synthetic-argument-secret",
      "synthetic-env-secret",
    ]) {
      await locate(terminal, hidden).expect({ not: true });
    }
  });

  await step("clear the stdio search", () => terminal.write("\u001b"), async () => {
    await locate(terminal, "/ stdio-summary").expect({ not: true });
    await locate(terminal, "~ in sync").unique().expect();
  });

  await step("select the MCP server with an ambiguous command", () => terminal.write("/ambiguous-summary\r"), async () => {
    await locate(terminal, /Name:\s+ambiguous-summary/).unique().expect();
    await locate(terminal, "Command:").expect({ not: true });
    await locate(terminal, "synthetic-inline-marker").expect({ not: true });
  });

  await step("clear the ambiguous command search", () => terminal.write("\u001b"), async () => {
    await locate(terminal, "/ ambiguous-summary").expect({ not: true });
    await locate(terminal, "~ in sync").unique().expect();
  });

  await step("select the described MCP server", () => terminal.write("/described-summary\r"), async () => {
    await locate(terminal, /Name:\s+described-summary/).unique().expect();
    await locate(terminal, "Authored description for described-summary").expect();
    await locate(terminal, "Command: node").expect({ not: true });
  });

  await step("quit", () => terminal.write("q"), async () => {
    assert.equal((await waitForExit(terminal)).exitCode, 0);
  });
});
