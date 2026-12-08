import assert from "node:assert/strict";
import { after, before } from "node:test";

import { defineFixture, expectSearchOpen, locate, step, waitForExit } from "./helpers.js";

// spec: tui-rendering/undescribed-mcp-server-renders-a-secret-safe-summary-in-detail
const journey = defineFixture("mcp-detail-summary", ["tui"], 80, 24, { mcpDetail: true });
before(journey.setup);
after(journey.cleanup);

journey.test("MCP details show a safe endpoint or command summary", async (terminal) => {
  await step("settled fixture baseline", () => {}, async () => {
    await locate(terminal, "~ in sync").unique().expect();
    await locate(terminal, "beta-skill").expect();
  });

  const selectServer = async (name: string): Promise<void> => {
    await step(`open search for ${name}`, () => terminal.write("/"), () => expectSearchOpen(terminal));
    await step(`filter to ${name}`, () => terminal.write(name), async () => {
      await locate(terminal, `/ ${name}`).expect();
    });
    await step(`apply ${name} filter`, () => terminal.write("\r"), async () => {
      await locate(terminal, `/ ${name}  1 match · esc clear · / edit`).unique().expect();
    });
  };
  const clearSearch = () => step("restore the unfiltered list", () => terminal.write("\u001b"), async () => {
    await locate(terminal, "beta-skill").expect();
    await locate(terminal, "esc clear").expect({ not: true });
  });

  await step("select the remote MCP server", () => selectServer("remote-summary"), async () => {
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

  await clearSearch();

  await step("select the stdio MCP server", () => selectServer("stdio-summary"), async () => {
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

  await clearSearch();

  await step("select the MCP server with an ambiguous command", () => selectServer("ambiguous-summary"), async () => {
    await locate(terminal, /Name:\s+ambiguous-summary/).unique().expect();
    await locate(terminal, "Command:").expect({ not: true });
    await locate(terminal, "synthetic-inline-marker").expect({ not: true });
  });

  await clearSearch();

  await step("select the described MCP server", () => selectServer("described-summary"), async () => {
    await locate(terminal, /Name:\s+described-summary/).unique().expect();
    await locate(terminal, "Authored description for described-summary").expect();
    await locate(terminal, "Command: node").expect({ not: true });
  });

  await step("quit", () => terminal.write("q"), async () => {
    assert.equal((await waitForExit(terminal)).exitCode, 0);
  });
});
