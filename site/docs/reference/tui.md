# Terminal UI reference

Keys, dialogs, and states of the [TUI](../glossary.md#tui), and what it saves when. To get started, see the [quick start](../quick-start.md).

## Launch

- `agent-marketplace` starts the TUI when standard input is a terminal and `AGENT_MARKETPLACE_NO_TUI` is not set.
- `agent-marketplace tui` always starts it.

If you have no user config yet, the TUI asks you to choose target harnesses once the config files validate. Harnesses it detects are pre-selected. Toggle them with `space`, then press `enter` to save a v4 user config (`~/.agents/config.yaml`) or `esc` to cancel. An existing file is left unchanged.

Every existing config root, including organization and personal-local, must declare exactly `apiVersion: agent-marketplace/v4`. Included fragments may omit the field or declare exact v4. Otherwise the TUI shows a `v4.api-version-required` or `v4.api-version` diagnostic naming the file and blocks actions that need the configuration. It never offers to convert the file and has no legacy reader. [Convert writable roots with an older released migrator before upgrading](../how-to/migrate-configuration.md); organization configuration is converted by its administrator.

Resource toggles, Marketplace installs, and the harness dialog (`H`) edit v4 config and then reload it from disk. A finished form does not by itself mean the write succeeded; the reload does. Cancel, sync-and-quit, and quit stay available. A refused operation starts no new work: it downloads nothing and writes no config, lock, or harness files of its own. It may still write logs, and recovery may first finish an interrupted earlier write, which changes the files that write recorded. Hosted runtime options such as dynamic selectors and hosted rebind are refused; see [current limits](../explanation/user-journeys.md#before-following-a-journey).

## Resource list

The list groups resources by status (**Required**, **Enabled**, **Pending sync**, **Stale**, **Broken**, **Available**, **Malformed**) and hides empty groups. Each row shows a scope letter (`G` user, `O` optional organization default, `P` project, `L` local, their combinations, `R` required, `P-` a project selection overridden by a local exclusion, blank for available or malformed rows), the resource kind, and `registry/name` (the source's repository name, or `(local)`). The right-hand detail pane lists the selecting configuration layers as `Source layer:` (for example `organization default (optional)`, `organization (required)`, `user`, `project`, `local`) and, for resources selected through collections, the collection name(s) as `Included via:`. `/` searches and `esc` clears; search also matches kind and source labels in every grouping.

A collection with known members is an expandable parent row (`▼`/`▶`) in every grouping, like a plugin row. Expanding it shows indented member rows beneath it, and the detail pane lists them as `Contains (N):` with their kinds. A member that does not resolve to a known resource still appears under the name in the collection definition, but cannot be toggled. Included sub-collections appear as `collection` member rows; the list shows them but does not expand them recursively. A member that is selected only through an installed collection cannot be toggled on its own; the notification strip says to toggle the collection instead.

`v` opens **View settings** to group by **Source** or **Kind** instead, optionally with a second grouping inside each section. `tab` or `↑`/`↓` move between the two fields, `←`/`→` (or `h`/`l`) change a field, `enter` accepts, and `esc` restores the previous grouping. Folds and the selected resource are kept. Outside the status grouping, rows that need attention appear once, in a pinned **Needs attention** section at the top, and not in their own section. A confirmed grouping is saved to `$XDG_STATE_HOME/agent-marketplace/tui.json` (default `~/.local/state/agent-marketplace/tui.json`) and restored on the next launch. It never touches a config or lockfile. A missing file silently falls back to the status grouping; a malformed, unreadable, or unsupported file falls back with a transient notice and is left alone until you confirm a change.

## Inspection

`d` switches the resource summary between the right side and below the list. The stacked summary shows Kind, Name, and Status, with action hints beside the fields when space permits. It saves the layout in `$XDG_STATE_HOME/agent-marketplace/tui.json` and restores it on the next launch. The full detail view keeps all fields.

Each confirmed grouping or layout change reads the preferences again before saving. When the file is valid and readable, it preserves the other preference last saved by another TUI window. An explicit change can repair a missing or invalid file using the other confirmed setting from this session, never an unconfirmed grouping preview. An unreadable file is left untouched.

If preferences cannot be read or saved, a `view preferences not saved` warning appears. The change remains active for this session only. Restart reads the existing file again, restoring the last successfully saved preferences when valid or using the startup fallback described above.

![Side-by-side resource summary using synthetic fixtures](../images/tui-description-layout/side-by-side.png)

![Stacked resource summary using synthetic fixtures](../images/tui-description-layout/stacked.png)

`enter` inspects a resource:

- Local resources open a file browser.
- An installable Marketplace skill loads the verified inspection of its exact revision in the background, showing `SKILL.md` first and fetching supporting text files when you select them. Browsing installs nothing and changes no config or lock.
- Binary files show identity details. Unavailable, corrupt, or mismatched content shows an error.
- An uninstalled Marketplace collection listed by endpoint discovery loads and verifies its exact published manifest in the background, then lists its members read-only. Browsing writes no config, lock, or harness files, and a fetch or digest-verification failure reports an inspection error without showing unverified members.
- Other uninstalled Marketplace rows show metadata without downloading content.
- Installed resources show their verified cached files, including a synthesized `SKILL.md` when supporting files are cached apart from the definition. Sync restores missing cached files.

## Selection

`space` on a resource opens the scope dialog (user, project, or local; see [Dialogs](#dialogs)). Required resources cannot be excluded. On a section header, `space` opens a bulk toggle for every eligible row in the section.

A new Marketplace resource has its exact revision verified before it is installed. If the revision has security findings, the TUI shows the verified preview and asks for confirmation; without findings it installs with no prompt. Capability metadata alone never triggers a prompt. Blocked and revoked rows can be inspected but not installed.

A new Git, GitHub/GitLab web, or directory source can be previewed and installed with `i`. Previewing does not write configuration or locks; blocked sources and invalid paths are refused before network access. Pick resources by kind (including collections), review the user, project, or local configuration file, and confirm. Git installs are bound to the previewed commit: if the ref moves before confirmation, the install is refused, the modal returns to Pick, and surviving picks are retained after re-preview. If the chosen scope's lock keeps the source at an older commit than the preview, the modal stays on Review with the picks and scope kept and shows the `agent-marketplace update` command that advances it, or lets you choose another scope, without previewing again. On the Source step, `tab` and `shift+tab` (or `↓` and `↑`) move between URL, Ref, and Path; the arrows stop at the first and last field. `→` moves from Pick to Review and never installs from Review; `←` returns one step. On Review, `↑`/`↓` (or `k`/`j`) choose the scope in the same order as `g`/`p`/`l`. Confirming the Source step with the URL, ref, and path of the shown preview returns to Pick without previewing again, and a changed field previews again. `esc` cancels from any step without writing.

`space` on an available member row beneath an expanded collection installs that single member as a direct selection in the chosen writable scope, without installing the parent collection or its sibling members. Members already installed through the collection itself stay protected: toggling them requires toggling the collection, and removing one member of an installed Git collection is a CLI [`remove`](./collections.md#removal) exclude, not a TUI toggle.

A selection change is saved to config as soon as you accept it, and stays saved if you quit without syncing. "Pending" means the harness folders still need a sync to match the config.

## Sync state

`s` syncs pending changes into the harness folders. The **Pending sync** group and the diagnostics view (`e`) show that run's materialization errors and warnings. Each error shows the same next-step guidance the CLI prints on its `hint:` line when the error's code has any, falling back to the view's own recovery copy otherwise.

When a resource declares [prerequisites](../glossary.md#prerequisite) under `metadata.requires`, its detail view shows a **Requires** section marking each valid entry `met`, `implied`, `preview`, `excluded`, or `unmet`, and a **Required by** section listing the selected resources that depend on it. A resource pulled in by [requirement expansion](./resource-prerequisites.md#requirement-expansion) carries a `req` badge after its name; a resource whose own prerequisite is unmet carries a `⚠` marker. Toggling a resource on notes each prerequisite that came along in the footer (`also selected …`, or `would also select …` when expansion is disabled). With expansion enabled, toggling off an implied resource, or a resource another selection still requires, removes any direct selection, writes the effective exclusion into the layer that selected its requiring resource, and shows each dependent's unmet warning in the footer and the diagnostics view (`e`). With expansion disabled, toggling off writes no exclusion solely because of a prerequisite.


## Hosted Marketplace discovery

Configured resources appear first, then each configured allowed Marketplace loads its complete discoverable catalog in the background. Cached resources and completed pages arrive progressively in the **Available** group, labeled with Marketplace and registry, so they can be browsed while later pages are still loading. The footer reports how many endpoints are `loading` or `failed`; a later-page failure keeps resources already received. Typing a search filters the rows already loaded: names match fuzzily, and tags, registry, and description match when each query word starts one of their words. A single supported kind identifier or label, such as `mcp` or `command`, also discovers every matching resource across the configured allowed Marketplaces, including resources beyond the first result page. Those kind results are added to ordinary text matches; name matches still sort first in each group, and the best match is selected. After `enter`, the query and match count stay above the list; `esc` clears it and `/` edits it again. About 250 milliseconds after you stop typing, the TUI also queries the remote endpoints. Clearing the search restores the browse inventory loaded so far; additional rows appear as pages arrive.

Ordinary free-text discovery shows at most 50 results per endpoint and query; kind discovery paginates until every matching resource is reached. [`agent-marketplace search`](./cli.md#search) remains the CLI alternative for general Marketplace searches. Cached results stay fresh for five minutes, and after a failed discovery the TUI can show stale results for up to 24 hours. An endpoint error alone does not mean your local files are out of sync. When Marketplace endpoints return a partial search page, the footer shows how many matches those endpoints returned out of their reported total and prompts you to refine the search. Press `e` for per-endpoint counts. Truncation is not an error and does not change sync drift.

## Reload versus update

- `r` reloads config and local state from disk. With a valid lock, discovery uses the exact snapshot it records.
- `s` syncs dependencies and generated output with your selections. A healthy Git lock stays at its recorded commit even if the branch has moved.
- `u` upgrades Git locks in all writable scopes (user, project, and local), then syncs. Its help label says "update caches", but it can also change lockfiles and installed resources. `agent-marketplace update --scope repo` does the repository-only equivalent. Before publishing, `u` applies the same selection check as `agent-marketplace update`. When a selection that resolved at the previously locked revision is renamed or removed upstream, the update fails with the same `was selected but not found` refusal and remediation line, and the locks, configuration, and harness outputs stay unchanged.

If a config layer has no lock, the TUI browses its source's current content and shows a warning; it does not create the lock. An existing invalid lock blocks that fallback.

If a valid lock names an exact Git snapshot that is not cached, for example after you pull an updated repository lock, the TUI warns you to press `s` or run `agent-marketplace sync --locked`. `r` does not fetch the snapshot. The affected selections and drift stay unverified until sync succeeds; the TUI never substitutes an older cache or the current branch. Sync fetches the locked commit without advancing a healthy lock. Corrupt snapshots and failed syncs remain errors, and CLI check and offline commands still fail while required snapshots are missing.

A Marketplace can republish a resource's archive without changing its content (an archive-evidence repair). If your lock still pins the old archive digest, `s` and `u` update the lock to the digest now served and re-download the verified artifact. The run still succeeds: `s` reports installed, removed, and warning counts, while `u` keeps its update warning-only notice; `e` lists the `marketplace.archive-evidence-refreshed` warning. With nothing to repair, the run stays quiet and does not rewrite the lock. If the new artifact cannot be fetched, or the lock is in a read-only scope such as a deployed organization lock, the operation fails and leaves your files and lock unchanged. See [lockfiles](./lockfiles.md) for the fields involved and `sync --locked`/`sync --check` behavior.

A configuration load error blocks selection changes until the file is fixed (`E` opens it in an editor). Catalog, resolution, and materialization failures keep the loaded rows visible: toggleable rows, including ones shown as unavailable, still open the scope dialog, and drift stays marked as failed.

The status bar shows sync drift, Marketplace endpoint health, the running operation, and error and warning counts when there is room. It shows `running` until the operation reports its first phase. Progress never means success; the operation and its reload from disk must finish. A successful sync notice reports installed, removed, and warning counts. Up to three short notices occupy dedicated rows between search and the panes, expire independently, and never cover detail text or dialogs. `N` opens the scrollable in-session Activity / Sync Log, which retains recent notices, sync counts, and changed output paths after notices expire; `esc` or `N` closes it. The log is not persisted. The footer always shows the command palette (`:`), help (`?`), and quit (`q`) keys; other hints drop out one at a time as the terminal narrows. While there are errors, the error, reload, and quit keys come first.

## Keys

When sync, update, or a Marketplace install changes owned hooks, diagnostics opens with the completed **Hook changes** listing and review warning. Press `esc` to close it and `e` to reopen it. Reloading preserves the review; the next completed materialization replaces it, clearing it if no hooks changed. A refusal before materialization keeps the previous review available.

| Action | Key |
|---|---|
| Move up or down | `k` / `j` or arrow keys |
| Half page down / up | `ctrl+d` / `ctrl+u` |
| Page down / up | `f`, `ctrl+f`, or `pgdown` / `b`, `ctrl+b`, or `pgup` |
| Jump to top / bottom | `g` or `home` / `G` or `end` |
| Fuzzy search | `/` |
| Apply / clear search | `enter` / `esc` |
| Install from an unconfigured source | `i` |
| Open the resource's scope dialog, or the section bulk-toggle dialog on a section header | `space` |
| Open View settings (grouping) | `v` |
| Switch the resource summary layout | `d` |
| View resource details or cached files | `enter` |
| Collapse / expand a section or a collection/plugin parent row | `h` / `l` or left / right |
| Toggle the current fold / collapse all / expand all | `za` / `zM` / `zR` |
| Open the command palette | `ctrl+k` or `:` |
| Sync pending changes | `s` |
| Reload from disk | `r` |
| Upgrade Git locks and sync | `u` |
| Change target harnesses | `H` |
| Choose a config to open in `$EDITOR` | `E` |
| View diagnostics and hook reviews | `e` |
| Show every binding | `?` |
| Quit | `q` |

In the file browser, `j` / `k` and the arrow keys move, `h` / left folds a directory, `l` / right expands it, `enter` toggles it, and `esc` or `q` returns to the list.

The command palette (`ctrl+k` or `:`) is a fuzzy-filtered list of resource-list actions with their keys: search, clear search (while a filter is applied), details, toggle, reload, sync, update, harnesses, config editor, view settings, **Toggle description layout**, Activity / Sync Log, help, diagnostics, fold commands, and quit. It opens only over the resource list at a supported size, and not while a search, dialog, or overlay is open or a `z` fold prefix is pending. Typed characters filter the labels (`q` and other letters are filter text here). `up` / `down` move, `enter` runs the action, `esc` closes, and `ctrl+c` still exits. Disallowed actions are hidden, eligibility is checked again on confirm, and each action has the same guards and confirmations as its key.

## Dialogs

- **Scope** (`space` on a resource): `g` user (global), `p` project, `l` local, `esc` cancel. On an optional organization Marketplace default, `g` disables the resource for this user by writing an exact exclusion to the v4 user config; pressing `g` again restores the default. On a non-required, non-machine-scope, non-Marketplace resource enabled in project config that supports personal-local exclusion, `l` disables it locally and pressing `l` again restores it. Project Marketplace pins keep `l` as a local installation-scope control; the dialog does not offer an ineffective local exclusion. Required resources stay protected, and machine-scope resources cannot be excluded locally.
- **Install from source** (`i`): enter a Git, web, or directory source, preview it without writes, pick resources, then choose a writable scope and confirm. Malformed rows cannot be selected, bundle paths are previewed individually, and a moved Git ref returns to Pick with the old and current commits. On the Source step, `tab`/`shift+tab` move between URL, Ref, and Path (wrapping), and `↑`/`↓` do too without wrapping. `←` or `backspace` returns to the previous step; `esc` cancels.
- **Section bulk toggle** (`space` on a section header): counts matching, eligible, and skipped rows (including folded and filter-matched descendants) and says why each was skipped. `g`, `p`, `l`, or `e` pick a scope, `+` or `-` a direction, `enter` confirms, and `esc` cancels at any stage. In bulk actions, `g` resolves optional organization defaults to user exclusions, and `l` resolves eligible project resources to personal-local exclusions; project Marketplace pins keep installation-scope controls. All eligible rows change in one transaction, and a failure leaves the layer untouched. Rows are checked again on confirm; a section whose members span several config layers asks you to pick a narrower one.
- **Harnesses** (`H`): `g` edits the user (global) list, `p` the project list, `space` toggles a harness, `enter` saves, `esc` cancels. The project list overrides the user list. Local scope has no harness list.
- **Config picker** (`E`): `g` user (global), `p` project, `l` local, `esc` cancel. The file opens in `$EDITOR` (or `vi`), and the TUI reloads when the editor exits. Meanwhile the terminal shows which file is open.

These letters mean something else outside dialogs: in the resource list, `g` jumps to the top and `e` opens diagnostics.

## Minimum terminal size

The TUI needs at least 50 columns by 12 rows. Below that it shows only a resize message and accepts only `q` and `ctrl+c`. Enlarging the window restores where you were.

## Mouse

The TUI enables cell-motion mouse reporting to receive scroll-wheel input. A vertical wheel event moves the resource-list or bundle-tree selection by one entry, or scrolls the file preview, help, errors, and Marketplace consent views by one line.

A left click on a resource-list row selects it; clicking the selected resource opens its file browser, like `enter`. Clicking a section header folds or unfolds it. In the file browser, clicking a file selects and previews it, and clicking a directory expands or collapses it. A click counts only if you press and release on the same cell, so a drag that starts in the list or tree does nothing. Modifier clicks do nothing, as do clicks on the header, search row, footer, an empty row, the right-hand pane, an overlay, a dialog, or the command palette, and clicks while you type a search.

Dragging with the left button in the details or file-preview pane, or across the diagnostics on the errors screen, highlights text and copies it on release. The errors-screen footer and blank padding are not selectable. Copying uses OSC52, which the terminal or multiplexer must support for text to reach the system clipboard. A click without a drag, or a drag that starts elsewhere, selects nothing. Scrolling, resizing, switching resource or file, or a change to the displayed diagnostics clears the highlight; `esc` dismisses it first. Other clicks, releases, and horizontal wheel events do nothing; Shift+vertical-wheel still scrolls vertically. During wheel bursts the list redraws at up to 60 frames per second, so fast scrolling always settles on the final selection. Because the TUI receives mouse events, native text selection may need a terminal-specific modifier (often Option or Shift).

## Logging while the TUI runs

While the TUI is on screen, logs go to the log file and are never printed to the terminal, even with `--debug`. See the [logging reference](./logging.md).

## Exit

- `q` lists pending installs (`+ install`) and removals (`- remove`) by name. Press `y` to sync before quitting, `n` to quit without syncing, or `esc` to stay. If only broken diagnostics remain, `q` exits without prompting. Quitting does not undo saved config edits.
- After sync, the TUI reloads from disk. If changes still need a sync, it stays open with a warning; press `q` to see what remains. If sync produces a new hook review or materialization warning, the TUI opens diagnostics before leaving.
- `ctrl+c`, `SIGINT`, and `SIGTERM` exit immediately. Finished filesystem work is not rolled back; the next launch shows the result.

## Related documentation

- [Quick start](../quick-start.md)
- [User journeys](../explanation/user-journeys.md)
- [Browse the hosted Marketplace](../how-to/browse-marketplace-resources.md)
