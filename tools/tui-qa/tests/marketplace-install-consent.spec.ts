import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { after, before } from "node:test";

import { defineFixture, locate, lockedGitCommit, sgr, step, waitForExit } from "./helpers.js";
import { installFinding } from "./marketplace-stub.js";
import { runAM } from "./process-helpers.js";

// spec: tui-interactions/marketplace-findings-require-consent-before-install
// spec: tui-interactions/marketplace-install-keeps-locked-sources-at-their-locked-revision
// spec: tui-mouse-navigation/scrollable-overlays-move-by-one-line
// spec: tui-rendering/consent-modal-leads-with-finding-summary-and-in-modal-controls
const journey = defineFixture("marketplace-install-consent", ["tui"], 80, 24, { marketplaceDiscovery: "findings" });
const acceptedJourney = defineFixture("marketplace-install-accepted-review", ["tui"], 80, 24, {
  marketplaceDiscovery: "findings",
  marketplaceRiskAccepted: true
});
before(journey.setup);
after(journey.cleanup);
before(acceptedJourney.setup);
after(acceptedJourney.cleanup);

const consentFrameRows = (screen: string, columns: number, rows: number): string[] => {
  const lines = screen.split("\n");
  const title = lines.findIndex((line) => line.includes("1 security finding"));
  assert.notEqual(title, -1, `finding count is missing:\n${screen}`);
  let top = title;
  while (top >= 0 && !lines[top].includes("╭")) top--;
  let bottom = title;
  while (bottom < lines.length && !lines[bottom].includes("╰")) bottom++;
  assert.ok(top >= 0 && bottom < lines.length, `consent frame borders are missing:\n${screen}`);

  const left = lines[top].indexOf("╭");
  const right = lines[top].lastIndexOf("╮");
  const frame = lines.slice(top, bottom + 1).map((line) => line.slice(left, right + 1));
  assert.equal(frame.length, rows, `consent frame is ${frame.length} rows in a ${rows}-row terminal`);
  assert.ok(frame[0].startsWith("╭") && frame[0].endsWith("╮"), `consent top border is incomplete:\n${frame.join("\n")}`);
  assert.ok(frame.at(-1)?.startsWith("╰") && frame.at(-1)?.endsWith("╯"), `consent bottom border is incomplete:\n${frame.join("\n")}`);
  for (const line of frame.slice(1, -1)) {
    assert.ok(line.startsWith("│") && line.endsWith("│"), `consent row escapes its frame: ${line}`);
  }
  for (const required of ["Review before installing this revision.", "[Y] Install", "[N] Cancel"]) {
    assert.ok(frame.some((line) => line.includes(required)), `consent frame omits ${required}:\n${frame.join("\n")}`);
  }
  assert.ok(frame[0].length <= columns, `consent frame exceeds ${columns} columns:\n${frame.join("\n")}`);
  return frame;
};

const consentPreviewRows = (frame: string[]): string[] => {
  const reason = frame.findIndex((line) => line.includes("Review before installing this revision."));
  const actions = frame.findIndex((line) => line.includes("[Y] Install") && line.includes("[N] Cancel"));
  assert.ok(reason >= 0 && actions > reason, `consent frame does not separate its preview and controls:\n${frame.join("\n")}`);
  return frame.slice(reason + 1, actions);
};

const screenPattern = (screen: string): RegExp =>
  new RegExp(screen.trim().split(/\s+/).map((word) => word.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("\\s*"));

journey.test("a Marketplace skill with findings installs only after consent", async (terminal) => {
  const fixture = journey.current();
  const repoConfig = path.join(fixture.repo, ".agents", "config.yaml");
  const repoLock = path.join(fixture.repo, ".agents", "lock.yaml");
  const userConfig = path.join(fixture.home, ".agents", "config.yaml");
  const userLock = path.join(fixture.home, ".agents", "lock.yaml");
  const betaSkill = path.join(fixture.repo, ".factory", "skills", "beta-skill", "SKILL.md");
  const installed = path.join(fixture.repo, ".factory", "skills", "org-review");
  const userInstalled = path.join(fixture.home, ".factory", "skills", "org-review");

  await step("settled fixture baseline", () => {}, async () => {
    await locate(terminal, "beta-skill").expect();
    await locate(terminal, "~ in sync").unique().expect({ timeout: 30_000 });
  });
  const unchangedByDecline = [repoConfig, repoLock, userConfig, userLock, betaSkill].map((file) => ({ file, bytes: fs.readFileSync(file) }));
  const commitBefore = lockedGitCommit(fs.readFileSync(repoLock, "utf8"));
  fixture.pushRegistryChange(
    "skills/beta-skill/SKILL.md",
    "---\nname: beta-skill\ndescription: Unlocked upstream revision\n---\n\n# Beta Skill\n\nNot pinned by the lock.\n"
  );

  await step("search the Marketplace", () => terminal.write("/org-review"), async () => {
    await locate(terminal, "market/tools/org-review").expect({ timeout: 10_000 });
  });
  await step("apply the search", () => terminal.write("\r"), async () => {
    await locate(terminal, "1 match · esc clear").expect();
  });
  const requestInstall = async (attempt: string): Promise<void> => {
    await step(`${attempt}: open the install scopes`, () => terminal.write(" "), async () => {
      await locate(terminal, "toggle project").unique().expect();
    });
    await step(`${attempt}: the verified plan asks for consent with its finding count`, () => terminal.write("p"), async () => {
      await locate(terminal, "1 security finding").unique().expect({ timeout: 30_000 });
      await locate(terminal, "findings (1):").unique().expect();
      consentFrameRows(await terminal.text(), 80, 24);
    });
  };

  await requestInstall("first request");
  await step("resize consent to an overflowing 50x12 viewport", () => terminal.resize(50, 12), async () => {
    await locate(terminal, /╭─{44}╮/).unique().expect();
    await locate(terminal, "1 security finding").unique().expect();
    consentFrameRows(await terminal.text(), 50, 12);
    assert.equal((await terminal.getSize()).rows, 12);
  });
  const consentTopScreen = await terminal.text();
  const consentTop = consentFrameRows(consentTopScreen, 50, 12);
  await step("jump to the end of the consent preview", () => terminal.write("G"), async () => {
    await locate(terminal, "provenance:").unique().expect();
  });
  for (let press = 1; press <= 3; press++) {
    const before = await terminal.text();
    const previous = consentPreviewRows(consentFrameRows(before, 50, 12));
    const old = locate(terminal, screenPattern(before));
    await old.expect();
    await step(`Up press ${press} scrolls consent by exactly one line`, () => terminal.write("\x1b[A"), async () => {
      await old.expect({ not: true });
      const current = consentPreviewRows(consentFrameRows(await terminal.text(), 50, 12));
      assert.deepEqual(current.slice(1), previous.slice(0, -1), "Up moves the consent preview up by one line");
    });
  }
  await locate(terminal, installFinding.code).unique().expect();
  await step("keyboard scrolling returns to the top", async () => {
    const old = locate(terminal, screenPattern(await terminal.text()));
    await old.expect();
    await terminal.write("\x1b[H");
    await old.expect({ not: true });
  }, async () => {
    assert.deepEqual(consentFrameRows(await terminal.text(), 50, 12), consentTop);
  });
  let consentDown: string[] = [];
  for (const code of [65, 64, 69, 68]) {
    const before = await terminal.text();
    const previous = consentFrameRows(before, 50, 12);
    const old = locate(terminal, screenPattern(before));
    await old.expect();
    await step(`wheel ${code} scrolls consent by exactly one line`, () => terminal.write(sgr(code, 25, 5, "M")), async () => {
      await old.expect({ not: true });
      const current = consentFrameRows(await terminal.text(), 50, 12);
      const currentBody = consentPreviewRows(current);
      const previousBody = consentPreviewRows(previous);
      assert.deepEqual(current.slice(0, 3), previous.slice(0, 3), "consent title and reason must remain fixed");
      assert.deepEqual(current.slice(-2), previous.slice(-2), "consent controls and border must remain fixed");
      const down = code === 65 || code === 69;
      assert.deepEqual(
        down ? currentBody.slice(0, -1) : currentBody.slice(1),
        down ? previousBody.slice(1) : previousBody.slice(0, -1),
        "only the consent body may scroll, one line per event"
      );
      if (code === 65) consentDown = current;
      else assert.deepEqual(current, down ? consentDown : consentTop, "reversal and Shift must preserve vertical wheel behavior");
    });
  }
  await step("resize consent to 120x34", () => terminal.resize(120, 34), async () => {
    await locate(terminal, "provenance:").unique().expect();
    consentFrameRows(await terminal.text(), 120, 34);
  });
  await step("restore the consent terminal size", () => terminal.resize(80, 24), async () => {
    await locate(terminal, "provenance:").expect({ not: true });
    consentFrameRows(await terminal.text(), 80, 24);
  });
  const assertCancelledWithoutWrites = (): void => {
    for (const { file, bytes } of unchangedByDecline) {
      assert.deepEqual(fs.readFileSync(file), bytes, `cancelling changed ${file}`);
    }
    assert.equal(fs.lstatSync(installed, { throwIfNoEntry: false }), undefined, "cancelling installed the project skill");
    assert.equal(fs.lstatSync(userInstalled, { throwIfNoEntry: false }), undefined, "cancelling installed a user skill");
  };
  await step("decline the install", () => terminal.write("n"), async () => {
    await locate(terminal, "1 security finding").expect({ not: true });
    await locate(terminal, /Status:\s+available via Marketplace/).unique().expect();
  });
  assertCancelledWithoutWrites();

  await requestInstall("second request");
  await step("cancel the second install with Escape", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "1 security finding").expect({ not: true });
    await locate(terminal, /Status:\s+available via Marketplace/).unique().expect();
  });
  assertCancelledWithoutWrites();

  await requestInstall("final request");
  await step("review the exact finding before confirmation", async () => {
    await terminal.write("G");
    await locate(terminal, installFinding.message).unique().expect();
  }, async () => {
    consentFrameRows(await terminal.text(), 80, 24);
  });
  await step("accept the install", () => terminal.write("y"), async () => {
    await locate(terminal, /Enabled\s+\(1\)/).unique().expect({ timeout: 30_000 });
    await locate(terminal, "~ in sync").unique().expect({ timeout: 30_000 });
  });
  assert.match(fs.readFileSync(repoConfig, "utf8"), /\n      - tools\/skill\/org-review\n/);
  const lock = fs.readFileSync(repoLock, "utf8");
  assert.ok(lock.includes(`\n        name: org-review\n        revision: ${fixture.marketplaceContentDigest}\n`), `repository lock does not pin org-review:\n${lock}`);
  assert.equal(lockedGitCommit(lock), commitBefore, "the consented install moved the Git source's locked commit");
  assert.equal(fs.readFileSync(betaSkill, "utf8"), fixture.expectedBetaSkillContent, "beta-skill left its locked revision");
  assert.equal(fs.readFileSync(path.join(installed, "SKILL.md"), "utf8"), fixture.expectedOrgSkillContent);
  assert.equal(fs.lstatSync(userInstalled, { throwIfNoEntry: false }), undefined, "the project consent installed a user skill");
  assert.deepEqual(fs.readFileSync(userConfig), unchangedByDecline.find(({ file }) => file === userConfig)?.bytes);
  assert.deepEqual(fs.readFileSync(userLock), unchangedByDecline.find(({ file }) => file === userLock)?.bytes);

  await step("quit", () => terminal.write("q"), async () => {
    assert.equal((await waitForExit(terminal)).exitCode, 0);
  });

  // runAM keeps the event loop free so the in-process Marketplace stub can answer.
  const check = await runAM(fixture, ["sync", "--check"]);
  assert.equal(check.status, 0, `${check.stdout}\n${check.stderr}`);
});

// spec: marketplace-resource-moderation/accept-only-the-reviewed-risks
acceptedJourney.test("a matching accepted review skips consent without hiding findings", async (terminal) => {
  const fixture = acceptedJourney.current();
  const repoConfig = path.join(fixture.repo, ".agents", "config.yaml");
  const repoLock = path.join(fixture.repo, ".agents", "lock.yaml");
  const installed = path.join(fixture.repo, ".factory", "skills", "org-review");
  const commitBefore = lockedGitCommit(fs.readFileSync(repoLock, "utf8"));
  fixture.pushRegistryChange(
    "skills/beta-skill/SKILL.md",
    "---\nname: beta-skill\ndescription: Unlocked upstream revision\n---\n\n# Beta Skill\n\nNot pinned by the lock.\n"
  );

  await step("settled accepted-review fixture", () => {}, async () => {
    await locate(terminal, "beta-skill").expect();
    await locate(terminal, "~ in sync").unique().expect({ timeout: 30_000 });
  });
  await step("search the Marketplace warning resource", () => terminal.write("/org-review"), async () => {
    await locate(terminal, "market/tools/org-review").expect({ timeout: 10_000 });
  });
  await step("apply the search", () => terminal.write("\r"), async () => {
    await locate(terminal, "1 match · esc clear").expect();
  });
  await step("open install scopes", () => terminal.write(" "), async () => {
    await locate(terminal, "toggle project").unique().expect();
  });
  await step("install without a consent prompt", () => terminal.write("p"), async () => {
    await locate(terminal, /Enabled\s+\(1\)/).unique().expect({ timeout: 30_000 });
    await locate(terminal, "~ in sync").unique().expect({ timeout: 30_000 });
    await locate(terminal, "Verified Marketplace install").expect({ not: true });
  });

  assert.match(fs.readFileSync(repoConfig, "utf8"), /\n      - tools\/skill\/org-review\n/);
  const lock = fs.readFileSync(repoLock, "utf8");
  assert.ok(lock.includes(`\n        name: org-review\n        revision: ${fixture.marketplaceContentDigest}\n`), `repository lock does not pin org-review:\n${lock}`);
  assert.equal(lockedGitCommit(lock), commitBefore, "the accepted install moved the Git source's locked commit");
  assert.equal(fs.readFileSync(path.join(installed, "SKILL.md"), "utf8"), fixture.expectedOrgSkillContent);
  assert.equal(fs.readFileSync(path.join(fixture.repo, ".factory", "skills", "beta-skill", "SKILL.md"), "utf8"), fixture.expectedBetaSkillContent);
  const check = await runAM(fixture, ["sync", "--check"]);
  assert.equal(check.status, 0, `${check.stdout}\n${check.stderr}`);
});
