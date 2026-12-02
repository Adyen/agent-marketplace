import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";

import { after, before } from "node:test";

import { defineFixture, locate, step, waitForExit } from "./helpers.js";

const journey = defineFixture("tui-requirements", ["tui"], 80, 24, { directorySource: true });
after(journey.cleanup);

// Seeds a directory source whose parent-skill declares requires: child-skill,
// plus a v4 repository config that selects only parent-skill with expansion
// enabled. Runs after the generic fixture setup so the TUI launches with the
// prerequisite topology already resolved.
before(async () => {
  await journey.setup();
  const fixture = journey.current();
  const source = fixture.registryURL;
  const writeSkill = (name: string, requires: string) =>
    fs.writeFileSync(
      path.join(source, "skills", name, "SKILL.md"),
      `---\nname: ${name}\ndescription: Prerequisite fixture ${name}\n${requires}---\n\n# ${name}\n`,
      { encoding: "utf8", mode: 0o644 }
    );
  const children = ["child-skill", "child-two", "child-three", "child-four"];
  for (const name of ["parent-skill", ...children]) {
    fs.mkdirSync(path.join(source, "skills", name), { recursive: true, mode: 0o700 });
  }
  writeSkill("parent-skill", `metadata:\n  requires:\n${children.map(name => `    - skill:${name}\n`).join("")}`);
  for (const name of children) writeSkill(name, "");
  const repoConfig = `apiVersion: agent-marketplace/v4\nharnesses: [factory]\nrequires: {expand: true}\nsources:\n  reqsrc:\n    directory: ${source}\nresources:\n  reqsrc:\n    include:\n      - skill/parent-skill\n`;
  fs.mkdirSync(path.join(fixture.repo, ".agents"), { recursive: true, mode: 0o700 });
  fs.writeFileSync(path.join(fixture.repo, ".agents", "config.yaml"), repoConfig, { encoding: "utf8", mode: 0o600 });
  // The generic fixture seeds the same directory under the user layer's `local`
  // alias; drop it so child-skill resolves only through the repo source and the
  // project-scope exclusion below governs it.
  fs.writeFileSync(path.join(fixture.home, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nharnesses: [factory]\n", { encoding: "utf8", mode: 0o600 });
});

// spec: tui-interactions/prerequisite-toggle-feedback-continues-after-notifications-expire
journey.test("prerequisite sections, markers, and toggle feedback", async (terminal) => {
  const fixture = journey.current();
  const repoConfig = path.join(fixture.repo, ".agents", "config.yaml");
  const hasSourceSelector = (config: string, selector: "include" | "exclude", resource: string): boolean => {
    const marker = "resources:\n  reqsrc:\n";
    const start = config.indexOf(marker);
    assert.notEqual(start, -1, "repository config is missing the reqsrc resource binding");
    const after = config.slice(start + marker.length);
    const nextSource = after.search(/\n  [^ \t\n#][^:\n]*:/);
    const source = after.slice(0, nextSource < 0 ? after.length : nextSource);
    const lines = source.split("\n");
    return lines.some((line, index) =>
      line === `    ${selector}: [${resource}]` ||
      (line === `    ${selector}:` && lines[index + 1] === `      - ${resource}`)
    );
  };
  const assertParentFocused = async () => {
    await locate(terminal, /\/\s+parent-skill\s+1 match/).expect();
    await locate(terminal, /Name:\s+parent-skill/).expect();
  };

  await step("expansion-selected child carries the req marker", () => {}, async () => {
    await locate(terminal, "parent-skill").expect();
    await locate(terminal, /child-skill\s+req/).expect();
    await locate(terminal, /~ \d+ out of sync/).expect();
  });

  await step("filter for parent", () => terminal.write("/parent-skill\r"), async () => {
    await assertParentFocused();
  });

  await step("clear filter", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "beta-skill").expect();
  });

  await step("refilter parent before the first project toggle", () => terminal.write("/\x15parent-skill\r"), async () => {
    await assertParentFocused();
    await locate(terminal, "Requires:").expect();
    await locate(terminal, /implied\s+skill\s+"child-skill"/).expect();
  });

  await step("open parent project toggle", () => terminal.write(" "), async () => {
    await locate(terminal, "toggle project").expect();
  });

  await step("toggle parent off", () => terminal.write("p"), async () => {
    await locate(terminal, /Status:\s+(available|excluded)/).expect({ timeout: 15_000 });
    const config = fs.readFileSync(repoConfig, "utf8");
    assert.equal(hasSourceSelector(config, "exclude", "skill/parent-skill"), true, config);
    assert.equal(hasSourceSelector(config, "include", "skill/parent-skill"), false, config);
  });

  await step("refilter parent after toggle off", () => terminal.write("/\x15parent-skill\r"), async () => {
    await assertParentFocused();
  });

  await step("open parent project toggle again", () => terminal.write(" "), async () => {
    await locate(terminal, "toggle project").expect();
  });

  await step("toggle parent on reports the first prerequisite", () => terminal.write("p"), async () => {
    await locate(terminal, /also selected skill "child-skill" \(required by skill "parent-skill"\)/).expect({ timeout: 15_000 });
    await locate(terminal, /also selected skill "child-two" \(required by skill "parent-skill"\)/).expect();
    await locate(terminal, /also selected skill "child-three" \(required by skill "parent-skill"\)/).expect();
    await locate(terminal, /also selected skill "child-four" \(required by skill "parent-skill"\)/).expect({ not: true });
    const config = fs.readFileSync(repoConfig, "utf8");
    assert.equal(hasSourceSelector(config, "exclude", "skill/parent-skill"), false, config);
    assert.equal(hasSourceSelector(config, "include", "skill/parent-skill"), true, config);
  });

  await step("the queued prerequisite appears after notification expiry", () => {}, async () => {
    await locate(terminal, /also selected skill "child-four" \(required by skill "parent-skill"\)/).expect({ timeout: 15_000 });
  });

  await step("clear filter", () => terminal.write("\x1b"), async () => {
    await locate(terminal, "esc clear").expect({ not: true });
  });

  await step("filter to the implied child", () => terminal.write("/child-skill\r"), async () => {
    await locate(terminal, /Name:\s+child-skill/).expect();
  });

  await step("open child project toggle", () => terminal.write(" "), async () => {
    await locate(terminal, "toggle project").expect();
  });

  await step("toggle child off excludes it and warns the dependent is unmet", () => terminal.write("p"), async () => {
    await (async () => {
      const deadline = Date.now() + 15_000;
      while (Date.now() < deadline) {
        if (/exclude:[^]*child-skill/.test(fs.readFileSync(repoConfig, "utf8"))) return;
        await new Promise((resolve) => setTimeout(resolve, 250));
      }
      assert.match(fs.readFileSync(repoConfig, "utf8"), /exclude:[^]*child-skill/);
    })();
    // The footer counts the resulting unmet prerequisite; its diagnostics
    // pane shows the warning text durably.
    await locate(terminal, /⚠ \d+ warnings/).expect({ timeout: 30_000 });
    await terminal.write("e");
    await locate(terminal, /skill "parent-skill" requires skill "child-skill", but it is not selected/).expect();
    await terminal.write("\x1b");
    await locate(terminal, /skill "parent-skill" requires skill "child-skill", but it is not selected/).expect({ not: true });
    await locate(terminal, /child-skill\s+req/).expect({ not: true });
  });

  await step("refilter to the requiring parent", async () => {
    await terminal.write("/");
    await terminal.write("\x15");
    await terminal.write("parent-skill\r");
  }, async () => {
    await locate(terminal, /parent-skill\s+⚠/).expect();
    await locate(terminal, /excluded\s+skill\s+"child-skill"/).expect();
  });

  await step("advisory reload shows preview rather than unmet", async () => {
    fs.writeFileSync(repoConfig, `apiVersion: agent-marketplace/v4\nharnesses: [factory]\nrequires: {expand: false}\nsources:\n  reqsrc:\n    directory: ${fixture.registryURL}\nresources:\n  reqsrc:\n    include:\n      - skill/parent-skill\n`, { encoding: "utf8", mode: 0o600 });
    await terminal.write("r");
  }, async () => {
    await locate(terminal, /preview\s+skill\s+"child-skill"/).expect();
    await locate(terminal, /unmet\s+skill\s+"child-skill"/).expect({ not: true });
  });

  await step("advisory exclusion remains excluded rather than preview", async () => {
    fs.appendFileSync(repoConfig, "    exclude:\n      - skill/child-skill\n");
    await terminal.write("r");
  }, async () => {
    await locate(terminal, /excluded\s+skill\s+"child-skill"/).expect();
    await locate(terminal, /preview\s+skill\s+"child-skill"/).expect({ not: true });
    await locate(terminal, /parent-skill\s+⚠/).expect();
  });

  await step("quit", async () => {
    await terminal.write("q");
    await locate(terminal, /Sync\+quit\?/).expect();
    await terminal.write("n");
  }, async () => {
    assert.equal((await waitForExit(terminal)).exitCode, 0);
  });
});
