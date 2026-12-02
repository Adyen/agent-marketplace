import assert from "node:assert/strict";
import { after, before } from "node:test";

import {
  clipboardWrites,
  defineFixture,
  findTextRun,
  locate,
  sgrDrag as drag,
  step,
  type TestTerminal,
  waitForExit,
  waitForInverse
} from "./helpers.js";

const journey = defineFixture("preview-selection", ["tui"], 80, 24, { overflowStatus: true });

// The previous frame keeps the summary visible, so wait for its row to move.
const waitForSummaryRow = async (terminal: TestTerminal, accept: (row: number) => boolean, want: string): Promise<void> => {
  const deadline = Date.now() + 5_000;
  for (;;) {
    const detail = await findTextRun(terminal, /Name:\s+skill-00/);
    if (accept(detail.y)) return;
    if (Date.now() > deadline) assert.fail(`expected ${want}, got row ${detail.y}`);
    await new Promise((resolve) => setTimeout(resolve, 50));
  }
};
before(journey.setup);
after(journey.cleanup);

// spec: tui-mouse-navigation/terminal-gestures-deliver-only-the-selected-text
// spec: tui-mouse-navigation/gestures-outside-selectable-text-do-not-copy
// spec: tui-mouse-navigation/scrolling-clears-selection-without-changing-navigation
// spec: tui-rendering/toggle-between-summary-layouts
// spec: tui-rendering/stacked-summary-lists-only-kind-name-and-status
journey.test("right-pane drag highlights, copies on release, and leaves wheel and clicks untouched", async (terminal) => {
  await step("settled overflowing catalog", () => {}, async () => {
    await locate(terminal, "beta-skill").expect();
    await locate(terminal, "~ in sync").unique().expect();
  });

  await step("wheel scroll still routes and emits no clipboard write", () => terminal.write("\x1b[<65;4;6M\x1b[<65;4;6M"), async () => {
    await locate(terminal, /Name:\s+skill-00/).unique().expect();
    await locate(terminal, /Source:/).expect();
    assert.equal(await terminal.getClipboard(), "");
  });

  await step("switch the resource summary below the list", () => terminal.write("d"), async () => {
    await waitForSummaryRow(terminal, (row) => row >= 12, "stacked summary in the lower half");
    const separator = await findTextRun(terminal, /─{20,}/);
    const summary = await findTextRun(terminal, /Name:\s+skill-00/);
    assert.ok(separator.y < summary.y, `separator row ${separator.y} should sit above the summary at row ${summary.y}`);
    const screen = await terminal.text();
    assert.match(screen, /Kind:/);
    assert.match(screen, /Status:/);
    assert.doesNotMatch(screen, /Source:/);
    assert.doesNotMatch(screen, /enter = full view/);
    const toggleHint = await findTextRun(terminal, /space - Toggle/);
    const fullViewHint = await findTextRun(terminal, /enter - Full View/);
    const status = await findTextRun(terminal, /Status:/);
    assert.equal(toggleHint.y, summary.y, "space hint should sit beside the Name row");
    assert.equal(fullViewHint.y, status.y, "enter hint should sit beside the Status row");
    assert.ok(fullViewHint.x > summary.x + summary.width, "enter hint should sit to the right of the fields");
  });

  await step("switch the resource summary back beside the list", () => terminal.write("d"), async () => {
    await waitForSummaryRow(terminal, (row) => row < 12, "side-by-side summary in the upper half");
    assert.doesNotMatch(await terminal.text(), /─{20,}/);
    await locate(terminal, /Source:/).expect();
    await locate(terminal, /enter = full view/).expect();
  });

  const run = await findTextRun(terminal, /Name:\s+skill-00/);
  const copied = run.text;
  await step("drag across the detail pane highlights and copies on release", async () => {
    await terminal.write(drag(run.x, run.y, run.x + run.width - 1, run.y));
  }, async () => {
    await waitForInverse(terminal, /Name:\s+skill-00/, 1);
    await terminal.waitClipboard(copied);
  });

  await step("wheel scroll clears the active highlight without a clipboard write", () => terminal.write("\x1b[<65;4;6M"), async () => {
    await locate(terminal, /Name:\s+skill-01/).unique().expect();
    await waitForInverse(terminal, /Name:\s+skill-01/, 0);
    assert.equal(await terminal.getClipboard(), copied);
  });

  await step("a click without drag copies nothing", () => terminal.write(drag(70, 5, 70, 5)), async () => {
    await waitForInverse(terminal, /Name:\s+skill-01/, 0);
    assert.equal(await terminal.getClipboard(), copied);
  });

  await step("a list-side drag selects nothing", () => terminal.write(drag(2, 3, 20, 3)), async () => {
    await waitForInverse(terminal, /Name:\s+skill-01/, 0);
    assert.equal(await terminal.getClipboard(), copied);
  });

  await step("quit without further input", () => terminal.write("q"), async () => {
    assert.equal((await waitForExit(terminal)).exitCode, 0);
  });
  assert.deepEqual(await clipboardWrites(terminal), [copied]);
});
