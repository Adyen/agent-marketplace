import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { after, before } from "node:test";

import { defineFixture, locate, step, waitForExit } from "./helpers.js";
import { runNonTTY } from "./process-helpers.js";

const journey = defineFixture("activity-log", ["tui"]);
before(journey.setup);
after(journey.cleanup);

journey.test("sync changes stay inspectable in the Activity / Sync Log", async (terminal) => {
  const fixture = journey.current();
  const localConfig = path.join(fixture.repo, ".agents", "config.local.yaml");
  const otherConfigs = [
    path.join(fixture.repo, ".agents", "config.yaml"),
    path.join(fixture.home, ".agents", "config.yaml"),
  ].map((file) => ({ file, bytes: fs.readFileSync(file) }));
  const assertOtherConfigsUnchanged = () => {
    for (const { file, bytes } of otherConfigs) {
      assert.deepEqual(fs.readFileSync(file), bytes, `local toggle changed ${file}`);
    }
  };
  const generatedSkill = path.join(fixture.repo, ".factory", "skills", "alpha-skill");
  const generatedContent = path.join(generatedSkill, "SKILL.md");

  await step("settled fixture baseline", () => {}, async () => {
    await locate(terminal, "alpha-skill").expect();
    await locate(terminal, "~ in sync").unique().expect({ timeout: 30_000 });
  });
  await step("compact terminal keeps footer controls", () => terminal.resize(50, 12), async () => {
    await locate(terminal, ": commands").unique().expect();
    await locate(terminal, "q quit").unique().expect();
  });

  await step("select available alpha-skill", () => terminal.write("G"), async () => {
    await locate(terminal, /Name:\s+alpha-skill/).unique().expect();
  });
  await step("open scope toggle", () => terminal.write(" "), async () => {
    await locate(terminal, "Local ✗").unique().expect();
  });
  await step("enable alpha-skill locally", () => terminal.write("l"), async () => {
    await locate(terminal, /Pending sync\s+\(1\)/).unique().expect({ timeout: 30_000 });
    await locate(terminal, "~ 1 out of sync").unique().expect({ timeout: 30_000 });
  });
  assert.equal(fs.readFileSync(localConfig, "utf8"), fixture.expectedLocalConfig);
  assertOtherConfigsUnchanged();
  assert.equal(fs.lstatSync(generatedSkill, { throwIfNoEntry: false }), undefined);

  await step("sync installs alpha-skill with concrete counts", () => terminal.write("s"), async () => {
    await locate(terminal, /Sync complete: 1 installed, 0 removed/).unique().expect({ timeout: 30_000 });
    await locate(terminal, "~ in sync").unique().expect({ timeout: 30_000 });
    await locate(terminal, /Name:\s+alpha-skill/).unique().expect();
    await locate(terminal, "q quit").unique().expect();
  });
  assert.equal(fs.lstatSync(generatedSkill).isSymbolicLink(), true);
  assert.equal(fs.readFileSync(generatedContent, "utf8"), fixture.expectedAlphaSkillContent);

  await step("notice expires while the log remains available", () => {}, async () => {
    await locate(terminal, "Sync complete:").expect({ not: true, timeout: 5_000 });
    await locate(terminal, /Name:\s+alpha-skill/).unique().expect();
  });
  await step("N opens the log after notification expiry", () => terminal.write("N"), async () => {
    await locate(terminal, "Activity / Sync Log").unique().expect();
    await locate(terminal, "esc/N close").unique().expect();
  });
  await step("scroll to the completed install", () => terminal.write("G"), async () => {
    await locate(terminal, "Sync complete:").expect();
    await locate(terminal, "1 installed").expect();
    await locate(terminal, /factory \(workspace\)\s+\+\s+alpha-skill/).expect();
  });
  await step("escape returns to the detail pane and footer", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "Activity / Sync Log").expect({ not: true });
    await locate(terminal, /Name:\s+alpha-skill/).unique().expect();
    await locate(terminal, "q quit").unique().expect();
  });

  await step("open the selected local resource", () => terminal.write(" "), async () => {
    await locate(terminal, /Local ✓/).unique().expect();
  });
  await step("disable alpha-skill locally", () => terminal.write("l"), async () => {
    await locate(terminal, "~ 1 out of sync").unique().expect({ timeout: 30_000 });
    await locate(terminal, /Available\s+\(1\)/).unique().expect();
  });
  const disabledConfig = fs.readFileSync(localConfig, "utf8");
  assert.match(disabledConfig, /^    exclude:\n      - skill\/alpha-skill$/m);
  assert.equal(disabledConfig.match(/^      - skill\/alpha-skill$/gm)?.length, 1, "disabled skill is still included");
  assertOtherConfigsUnchanged();
  await step("sync removes alpha-skill with concrete counts", () => terminal.write("s"), async () => {
    await locate(terminal, /Sync complete: 0 installed, 1 removed/).unique().expect({ timeout: 30_000 });
    await locate(terminal, "~ in sync").unique().expect({ timeout: 30_000 });
  });
  assert.equal(fs.lstatSync(generatedSkill, { throwIfNoEntry: false }), undefined, "sync kept the deselected skill");

  await step("palette finds Activity / Sync Log", () => terminal.write(":activity"), async () => {
    await locate(terminal, "Command palette").unique().expect();
    await locate(terminal, "1/1").unique().expect();
    await locate(terminal, "Activity / Sync Log").unique().expect();
  });
  await step("palette opens the scrollable activity history", () => terminal.write("\r"), async () => {
    await locate(terminal, "Activity / Sync Log").unique().expect();
    await locate(terminal, "esc/N close").unique().expect();
  });
  await step("scroll to the recorded removal", () => terminal.write("G"), async () => {
    await locate(terminal, "Sync complete: 0 installed").expect();
    await locate(terminal, /factory \(workspace\)\s+-\s+alpha-skill/).expect();
  });
  await step("N closes the palette-opened log", () => terminal.write("N"), async () => {
    await locate(terminal, "Activity / Sync Log").expect({ not: true });
    await locate(terminal, "q quit").unique().expect();
  });

  await step("quit", () => terminal.write("q"), async () => {
    assert.equal((await waitForExit(terminal)).exitCode, 0);
  });
  const check = runNonTTY(fixture, ["sync", "--check"], 30_000);
  if (check.error) throw check.error;
  assert.equal(check.status, 0, `${check.stdout}\n${check.stderr}`);
});
