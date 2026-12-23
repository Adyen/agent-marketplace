import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { pathToFileURL } from "node:url";

import { binary, isolatedEnvironment, runAM, write } from "./process-helpers.js";
import { createMarketplaceStub, type MarketplaceStub } from "./marketplace-stub.js";

const alphaSkillContent = "---\nname: alpha-skill\ndescription: Available alpha fixture skill\n---\n\n# Alpha Skill\n\nAlpha fixture body.\n";
const betaSkillContent = "---\nname: beta-skill\ndescription: Synced beta fixture skill\n---\n\n# Beta Skill\n\nBeta fixture body.\n";

export type OrganizationFixtureMode = "missing-lock" | "published-lock";

export interface FixtureOptions {
  marketplaceAcquisitionGate?: () => Promise<void>;
  directorySource?: boolean;
  pluginSource?: boolean;
  mcpDetail?: boolean;
  overflowStatus?: boolean;
  overflowCount?: number;
  overflowSupportingFiles?: boolean;
  neutralConfiguredSkill?: boolean;
  // Installs a v4 organization layer at <root>/etc/agent-marketplace that
  // declares one exact Marketplace skill:
  //  - "missing-lock" leaves the organization acquisition lock absent, so a
  //    consumer must acquire a verified transient lock without writing policy.
  //    The initial fixture sync is skipped to keep the TUI's first load cold.
  //  - "published-lock" publishes the same exact lock alongside the config.
  organization?: OrganizationFixtureMode;
  marketplaceCollectionInspection?: boolean;
  optionalOrganization?: boolean;
  userMarketplaceDrift?: boolean;
  userMarketplaceRemoved?: boolean;
  // The stub serves placeholder archives that do not hash to their digest.
  mismatchedPlaceholderArchive?: boolean;
  // Leaves ~/.agents/config.yaml absent and skips the fixture sync so the TUI
  // opens first-run harness setup. ~/.claude marks Claude Code as installed.
  firstRun?: boolean;
  // Registers the stub as the user's "market" endpoint without selecting
  // anything, and lets a search find its installable skill. "findings"
  // assesses that skill with a warning so installing it requires consent.
  // "mixed-denial" adds a blocked endpoint alongside the allowed stub.
  marketplaceDiscovery?: "plain" | "findings" | "mixed-denial" | "startup-browse" | "adapters";
  extraBrowseRows?: number;
  failBrowseContinuation?: boolean;
  // Adds an unconfigured local Git registry for install-from-source journeys.
  adHocSource?: boolean;
  sshPromptSource?: boolean;
  // Seeds the Git registry with collection "starter", whose only member is
  // alpha-skill.
  collection?: boolean;
  transparentCollection?: boolean;
  // Seeds the Git registry with hostile-skill, whose description and body
  // carry terminal control bytes, and a skill folder whose name carries an
  // erase-display sequence, which makes it malformed.
  hostileMetadata?: boolean;
  // Writes the Git registry URL with a trailing slash, as users may.
  trailingSlashRegistry?: boolean;
  // Adds commands/broken-command.md with unparseable frontmatter next to the
  // skills/ folder. Only a directorySource root discovers commands there.
  malformedCommand?: boolean;
}

export interface Fixture {
  root: string;
  home: string;
  repo: string;
  launcher: string;
  pidFile: string;
  launchStartedAtMS?: number;
  marketplaceSearchRequestsAtLaunch?: number;
  marketplaceBrowseRequestsAtLaunch?: number;
  registryURL: string;
  adHocSourceURL?: string;
  env: Record<string, string>;
  cacheDir: string;
  stateDir: string;
  expectedAlphaSkillContent: string;
  expectedBetaSkillContent: string;
  expectedRepoConfig: string;
  expectedLocalConfig: string;
  userLockPath?: string;
  marketplaceDriftedArchiveDigest?: string;
  orgConfigPath?: string;
  orgLockPath?: string;
  expectedOrgConfig?: string;
  expectedOrgSkillContent?: string;
  marketplaceAcquisitionDataRequestCount?: () => number;
  marketplaceAcquisitionDataRequestPaths?: () => string[];
  marketplaceArchiveDigest?: string;
  marketplaceURL?: string;
  marketplaceContentDigest?: string;
  marketplaceArchiveFetches?: () => { placeholder: string[]; final: string[] };
  marketplaceSearchRequestCount?: () => number;
  marketplaceBrowseRequestCount?: () => number;
  marketplaceWaitForBrowseFirstPage?: () => Promise<void>;
  marketplaceReleaseBrowseFirstPage?: () => void;
  marketplaceWaitForBrowseLaterPage?: () => Promise<void>;
  marketplaceReleaseBrowsePages?: () => void;
  marketplaceDelayNextAcquisition?: (ms: number) => void;
  marketplaceDelayedAcquisitionCount?: () => number;
  removeMarketplaceLatest?: () => void;
  removeMarketplaceExactRevision?: () => void;
  // Injects the verified adapter profile/package fixture (from
  // tools/tui-qa/placefixturegen) into the Marketplace stub.
  setMarketplaceAdapterFixture?: (doc: unknown) => void;
  // Toggles stub archive corruption for the adapter package, so the public
  // install path must refuse bytes that do not hash to the advertised digest.
  setMarketplaceAdapterArchiveCorruption?: (corrupt: boolean) => void;
  // Commits a file change to the Git registry and pushes it, moving the ref
  // past the commit the repository lock pins. Null content removes the path.
  pushRegistryChange(relativePath: string, content: string | null): void;
  resetPersonalState(): void;
  cleanup(): void;
}

const git = (cwd: string, env: Record<string, string>, args: string[]): void => {
  execFileSync("git", args, { cwd, env, stdio: ["ignore", "pipe", "pipe"], timeout: 30_000 });
};

const shellQuote = (value: string): string => `'${value.replaceAll("'", `'"'"'`)}'`;

const orgConfigContent = (marketplaceURL: string, required: boolean): string =>
  `apiVersion: agent-marketplace/v4\nsources:\n  org-market:\n    marketplace: ${marketplaceURL}\nresources:\n  org-market:\n    include:\n      - tools/skill/org-review\n${required ? "    required: true\n" : ""}`;

const orgLockContent = (stub: MarketplaceStub): string =>
  `apiVersion: agent-marketplace-lock/v2\nscope: organization\nmarketplaces:\n  - url: ${stub.url}\n    instance_id: ${stub.instanceID}\n    registry_bindings:\n      - name: ${stub.registrySlug}\n        registry_id: ${stub.registryID}\n    resources:\n      - registry_name: ${stub.registrySlug}\n        registry_id: ${stub.registryID}\n        kind: skill\n        name: ${stub.resourceName}\n        revision: ${stub.contentDigest}\n        content_digest: ${stub.contentDigest}\n        archive_digest: ${stub.archiveDigest}\n        acquisition: mirror\n`;

export const createFixture = async (name: string, options: FixtureOptions = {}): Promise<Fixture> => {
  if (!/^[a-z0-9-]+$/.test(name)) throw new Error(`unsafe fixture name ${JSON.stringify(name)}`);
  if (!fs.existsSync(binary)) throw new Error(`TUI QA binary not found: ${binary}`);
  if (options.firstRun && (options.directorySource || options.userMarketplaceDrift || options.userMarketplaceRemoved || options.organization)) {
    throw new Error("firstRun fixtures start without a user config and cannot combine with other layers");
  }
  if (options.marketplaceDiscovery && (options.firstRun || options.directorySource || options.userMarketplaceDrift || options.userMarketplaceRemoved || options.organization)) {
    throw new Error("marketplaceDiscovery fixtures own the user config and cannot combine with other layers");
  }
  const root = fs.mkdtempSync(path.join(os.tmpdir(), `agent-marketplace-tui-${name}-`));
  let stub: MarketplaceStub | undefined;
  try {
    const home = path.join(root, "home");
    const repo = path.join(root, "workspace");
    const registries = path.join(root, "registries");
    const tmp = path.join(root, "tmp");
    const xdg = path.join(root, "xdg");
    for (const directory of [home, repo, registries, tmp, xdg]) fs.mkdirSync(directory, { recursive: true, mode: 0o700 });

    let orgConfigPath: string | undefined;
    let orgLockPath: string | undefined;
    let expectedOrgConfig: string | undefined;
    let expectedOrgSkillContent: string | undefined;
    let postSyncUserConfig: string | undefined;
    let marketplaceAcquisitionDataRequestCount: (() => number) | undefined;
    let marketplaceAcquisitionDataRequestPaths: (() => string[]) | undefined;
    let marketplaceDelayNextAcquisition: ((ms: number) => void) | undefined;
    let marketplaceDelayedAcquisitionCount: (() => number) | undefined;
    if (options.organization || options.userMarketplaceDrift || options.userMarketplaceRemoved || options.marketplaceDiscovery) {
      stub = await createMarketplaceStub({
        acquisitionGate: options.marketplaceAcquisitionGate,
        mismatchedPlaceholderArchive: options.mismatchedPlaceholderArchive,
        searchableInstall: Boolean(options.marketplaceDiscovery),
        searchableCollection: Boolean(options.marketplaceCollectionInspection),
        installFindings: options.marketplaceDiscovery === "findings",
        startupBrowse: options.marketplaceDiscovery === "startup-browse",
        adapterItems: options.marketplaceDiscovery === "adapters",
        extraBrowseRows: options.extraBrowseRows,
        failBrowseContinuation: options.failBrowseContinuation
      });
    }
    if (options.organization && stub) {
      const configPath = path.join(root, "etc", "agent-marketplace", "config.yaml");
      const config = orgConfigContent(stub.url, !options.optionalOrganization);
      write(configPath, config);
      // The runtime derives the lock path from the canonical (symlink-free)
      // config path and names that path in its errors, so compute the expected
      // location the same way (macOS keeps the real temp dir behind /var).
      const lockPath = path.join(path.dirname(fs.realpathSync(configPath)), "lock.yaml");
      const lock = orgLockContent(stub);
      if (options.organization === "published-lock") write(lockPath, lock);
      orgConfigPath = configPath;
      orgLockPath = lockPath;
      expectedOrgConfig = config;
      expectedOrgSkillContent = stub.materializedSkillContent;
      marketplaceAcquisitionDataRequestCount = stub.acquisitionDataRequestCount;
      marketplaceAcquisitionDataRequestPaths = stub.acquisitionDataRequestPaths;
      marketplaceDelayNextAcquisition = stub.delayNextAcquisition;
      marketplaceDelayedAcquisitionCount = stub.delayedAcquisitionCount;
    }
    if ((options.userMarketplaceDrift || options.userMarketplaceRemoved || options.marketplaceDiscovery) && stub) {
      expectedOrgSkillContent = stub.materializedSkillContent;
    }

    const env = isolatedEnvironment(root, home, tmp, xdg, orgConfigPath);
    if (options.sshPromptSource) {
      const fakeSSH = path.join(root, "git-ssh-prompt");
      write(
        fakeSSH,
        "#!/bin/bash\n{ printf 'Are you sure you want to continue connecting (yes/no/[fingerprint])?' >/dev/tty; IFS= read -r answer </dev/tty; } 2>/dev/null || true\nprintf 'Host key verification failed.\\n' >&2\nexit 255\n",
        0o700
      );
      env.GIT_SSH = fakeSSH;
      env.GIT_SSH_COMMAND = shellQuote(fakeSSH);
    }
    const source = path.join(registries, "source");
    write(path.join(source, "skills", "alpha-skill", "SKILL.md"), alphaSkillContent);
    write(path.join(source, "skills", "beta-skill", "SKILL.md"), betaSkillContent);
    if (options.mcpDetail) {
      write(path.join(source, ".mcp.json"), `{"mcpServers":{"remote-summary":{"url":"https://user:synthetic-url-password@example.invalid/mcp?token=synthetic-query-secret#synthetic-fragment","headers":{"Authorization":"synthetic-header-secret"},"oauthClientSecret":"synthetic-oauth-secret"},"stdio-summary":{"command":"/opt/mcp-tools/bin/npx","args":["--synthetic-standalone-flag","@org/mcp-server","--token","synthetic-argument-secret"],"env":{"TOKEN":"synthetic-env-secret"}},"ambiguous-summary":{"command":"/usr/bin/tool --token base64/synthetic-inline-marker"},"described-summary":{"description":"Authored description for described-summary","command":"node","args":["described-server.js"]}}}`);
    }
    if (options.malformedCommand) {
      if (!options.directorySource) throw new Error("malformedCommand needs directorySource, whose root discovers commands/");
      write(path.join(source, "commands", "broken-command.md"), "---\ndescription: [unterminated\n---\n\nBroken command\n");
    }
    if (options.hostileMetadata) {
      write(
        path.join(source, "skills", "hostile-skill", "SKILL.md"),
        '---\nname: hostile-skill\ndescription: "Hostile \\e]0;PWNED\\a\\e[2J tail"\n---\n\n# Hostile \x1b[31mred\x1b[0m\n'
      );
      write(path.join(source, "skills", "evil\x1b[2Jname", "SKILL.md"), "---\nname: evil\x1b[2Jname\ndescription: Evil name\n---\n");
    }
    if (options.transparentCollection) {
      write(path.join(source, ".mcp.json"), `{"mcpServers":{"genai-psx":{"command":"node","args":["mcp.js"]}}}`);
      write(path.join(source, "collections", "suite", "COLLECTION.yaml"),
        "name: suite\nresources:\n  - name: alpha-skill\n  - name: genai-psx\n    kind: mcpserver\n");
      write(path.join(repo, "collections", "suite", "COLLECTION.yaml"),
        "name: consumer-decoy\nresources:\n  - name: CONSUMER-COLLECTION-DECOY\n");
    } else if (options.collection) {
      write(path.join(source, "skills", "collections", "starter", "COLLECTION.yaml"), "name: starter\nversion: 1.0.0\nresources:\n  - name: alpha-skill\n    kind: skill\n");
    }
    const overflowSkills = options.overflowStatus ? Array.from({ length: options.overflowCount ?? 30 }, (_, index) => `skill-${String(index).padStart(2, "0")}`) : [];
    for (const name of overflowSkills) {
      write(path.join(source, "skills", name, "SKILL.md"), `---\nname: ${name}\ndescription: Status overflow fixture\n---\n\n# ${name}\n`);
      if (options.overflowSupportingFiles) {
        write(path.join(source, "skills", name, "notes.md"), "Supporting notes preview\n");
      }
    }
    // A separate "helpers" source path keeps kind text out of the row's source label.
    if (options.neutralConfiguredSkill) {
      write(path.join(source, "helpers", "quiet-helper", "SKILL.md"), "---\nname: quiet-helper\ndescription: Quiet helper fixture\n---\n\n# quiet-helper\n");
    }
    let registryURL: string;
    let expectedRepoConfig: string;
    if (options.pluginSource) {
      const pluginCatalog = path.join(registries, "t");
      write(path.join(pluginCatalog, ".claude-plugin", "marketplace.json"),
        `{"name":"team","plugins":[{"name":"kit","source":"./plugins/kit"}]}`);
      write(path.join(pluginCatalog, "plugins", "kit", ".claude-plugin", "plugin.json"),
        `{"name":"kit","description":"Review fixture plugin"}`);
      write(path.join(pluginCatalog, "plugins", "kit", "skills", "review", "SKILL.md"),
        "---\nname: review\ndescription: Review plugin member\n---\n\nReview member.\n");
      write(path.join(pluginCatalog, "plugins", "kit", "hooks", "hooks.json"),
        `{"Stop":[{"hooks":[{"type":"command","command":"echo notify"}]}]}`);
      write(path.join(pluginCatalog, "plugins", "kit", ".mcp.json"),
        `{"mcpServers":{"idx":{"command":"echo"}}}`);
      registryURL = pluginCatalog;
      expectedRepoConfig =
        `apiVersion: agent-marketplace/v4\nmaterialization: {mode: file}\nsources:\n  team:\n    directory: ${pluginCatalog}\n    format: claude-marketplace\nresources:\n  team:\n    include:\n      - plugin/kit\n`;
      write(path.join(home, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nharnesses: [claude]\n");
      write(path.join(repo, ".agents", "config.yaml"), expectedRepoConfig);
    } else if (options.directorySource) {
      registryURL = source;
      expectedRepoConfig = "";
      write(path.join(home, ".agents", "config.yaml"), `apiVersion: agent-marketplace/v4\nharnesses: [factory, gemini, devin]\nsources:\n  local:\n    directory: ${source}\n`);
    } else {
      git(source, env, ["init", "--quiet", "--initial-branch=main"]);
      git(source, env, ["add", "."]);
      git(source, env, ["-c", "user.name=TUI QA", "-c", "user.email=tui-qa@example.invalid", "commit", "--quiet", "-m", "Seed TUI fixture"]);
      const bareRegistry = path.join(registries, "fixture.git");
      git(registries, env, ["clone", "--quiet", "--bare", source, bareRegistry]);
      registryURL = `${pathToFileURL(bareRegistry).href}${options.trailingSlashRegistry ? "/" : ""}`;
      const neutralSource = options.neutralConfiguredSkill ? `  quiet:\n    git: ${registryURL}\n    ref: main\n    path: helpers\n` : "";
      const neutralResource = options.neutralConfiguredSkill ? "  quiet:\n    include:\n      - skill/quiet-helper\n" : "";
      // The removed-pin journey adds a Factory rule beside the skills after its successful updates.
      const sourceLayout = options.userMarketplaceRemoved ? "    source_harness: factory\n" : options.transparentCollection || options.mcpDetail ? "" : "    path: skills\n";
      expectedRepoConfig = `apiVersion: agent-marketplace/v4\nsources:\n  fixture:\n    git: ${registryURL}\n    ref: main\n${sourceLayout}${neutralSource}resources:\n  fixture:\n    include:\n      - skill/beta-skill\n${overflowSkills.map((name) => `      - skill/${name}\n`).join("")}${neutralResource}`;
      if ((options.userMarketplaceDrift || options.userMarketplaceRemoved) && stub) {
        const required = options.userMarketplaceDrift ? "    required: true\n" : "";
        write(path.join(home, ".agents", "config.yaml"), `apiVersion: agent-marketplace/v4\nharnesses:\n  - factory\nsources:\n  user-market:\n    marketplace: ${stub.url}\nresources:\n  user-market:\n    include:\n      - tools/skill/org-review\n${required}`);
      } else if (options.firstRun) {
        fs.mkdirSync(path.join(home, ".claude"), { recursive: true, mode: 0o700 });
      } else if (options.marketplaceDiscovery && stub) {
        const mixedDenial = options.marketplaceDiscovery === "mixed-denial";
        const allowlist = mixedDenial
          ? `allowed_marketplaces:\n  - '^${stub.url.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}$'\n`
          : "";
        const deniedSource = mixedDenial ? "  denied-market:\n    marketplace: http://127.0.0.1:1\n" : "";
        const baseUserConfig = `apiVersion: agent-marketplace/v4\nharnesses:\n  - factory\nsources:\n  market:\n    marketplace: ${stub.url}\n`;
        const userConfig = `${baseUserConfig}${deniedSource}${allowlist}`;
        const configPath = path.join(home, ".agents", "config.yaml");
        write(configPath, mixedDenial ? baseUserConfig : userConfig);
        if (mixedDenial) postSyncUserConfig = userConfig;
      } else {
        write(path.join(home, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nharnesses:\n  - factory\nsources: {}\n");
      }
      write(path.join(repo, ".agents", "config.yaml"), expectedRepoConfig);
    }
    let adHocSourceURL: string | undefined;
    let adHocSource = "";
    let adHocBareRegistry = "";
    if (options.adHocSource) {
      adHocSource = path.join(registries, "ad-hoc-source");
      adHocBareRegistry = path.join(registries, "ad-hoc-source.git");
      write(path.join(adHocSource, "skills", "ad-hoc-alpha", "SKILL.md"), "---\nname: ad-hoc-alpha\ndescription: An unconfigured source skill\n---\n\n# Ad Hoc Alpha\n");
      write(path.join(adHocSource, "skills", "ad-hoc-second", "SKILL.md"), "---\nname: ad-hoc-second\ndescription: A second unconfigured skill\n---\n\n# Ad Hoc Second\n");
      write(path.join(adHocSource, "skills", "ad-hoc-broken", "SKILL.md"), "---\nname: [\n---\nBroken fixture.\n");
      write(path.join(adHocSource, "commands", "ad-hoc-command.md"), "---\nname: ad-hoc-command\ndescription: An unconfigured source command\n---\n\n# Ad Hoc Command\n");
      git(adHocSource, env, ["init", "--quiet", "--initial-branch=main"]);
      git(adHocSource, env, ["add", "."]);
      git(adHocSource, env, ["-c", "user.name=TUI QA", "-c", "user.email=tui-qa@example.invalid", "commit", "--quiet", "-m", "Seed ad-hoc source"]);
      git(registries, env, ["clone", "--quiet", "--bare", adHocSource, adHocBareRegistry]);
      adHocSourceURL = pathToFileURL(adHocBareRegistry).href;
      const fixtureRegistryPattern = `^${registryURL.replace(/\.git$/, "").replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}$`;
      const adHocRegistryPattern = `^${adHocSourceURL.replace(/\.git$/, "").replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}$`;
      const allowedRegistries = [
        `  - ${JSON.stringify(fixtureRegistryPattern)}`,
        `  - ${JSON.stringify(adHocRegistryPattern)}`
      ];
      if (options.sshPromptSource) allowedRegistries.push(`  - ${JSON.stringify("^example\\.invalid/owner/repo$")}`);
      write(path.join(home, ".agents", "config.yaml"), [
        "apiVersion: agent-marketplace/v4",
        "harnesses: [factory]",
        "allowed_registries:",
        ...allowedRegistries,
        "sources: {}",
        ""
      ].join("\n"));
    }
    git(repo, env, ["init", "--quiet", "--initial-branch=main"]);

    // Keep the missing-lock fixture cold so the TUI's first real-terminal load
    // must perform transient acquisition, and the first-run fixture cold so the
    // TUI's first sync follows harness setup. The published-lock counterpart
    // gets the normal preflight sync. It runs without blocking the event loop
    // so the organization Marketplace stub can answer it.
    if (options.organization !== "missing-lock" && !options.firstRun) {
      const initialSync = await runAM({ repo, env }, ["sync"]);
      if (initialSync.status !== 0) {
        throw new Error(`fixture sync failed (exit ${initialSync.status}):\n${initialSync.stdout}\n${initialSync.stderr}`);
      }

      if (options.pluginSource) {
        const pluginSkill = path.join(repo, ".claude", "skills", "kit-review", "SKILL.md");
        if (!fs.lstatSync(pluginSkill, { throwIfNoEntry: false })) {
          const repoSkills = path.join(repo, ".claude", "skills");
          const homeSkills = path.join(home, ".claude", "skills");
          const repoEntries = fs.readdirSync(repoSkills, { withFileTypes: true }).map((entry) => entry.name).join(", ");
          const homeEntries = fs.existsSync(homeSkills) ? fs.readdirSync(homeSkills, { withFileTypes: true }).map((entry) => entry.name).join(", ") : "missing";
          throw new Error(`fixture kit plugin member was not materialized: repo=[${repoEntries}] home=[${homeEntries}]\n${initialSync.stdout}\n${initialSync.stderr}`);
        }
      } else if (options.directorySource) {
        for (const skill of ["alpha-skill", "beta-skill"]) {
          for (const rootPath of [path.join(home, ".factory", "skills"), path.join(home, ".gemini", "skills"), path.join(home, ".config", "devin", "skills")]) {
            if (fs.lstatSync(path.join(rootPath, skill), { throwIfNoEntry: false })) throw new Error(`fixture ${skill} was unexpectedly materialized`);
          }
        }
      } else {
        const betaSkill = path.join(repo, ".factory", "skills", "beta-skill");
        if (!fs.lstatSync(betaSkill).isSymbolicLink()) throw new Error("fixture beta-skill is not a symlink");
        if (fs.lstatSync(path.join(repo, ".factory", "skills", "alpha-skill"), { throwIfNoEntry: false })) throw new Error("fixture alpha-skill was unexpectedly materialized");
      }
      if (options.userMarketplaceDrift && stub) {
        stub.driftArchiveDigest();
      }
    }
    if (postSyncUserConfig) write(path.join(home, ".agents", "config.yaml"), postSyncUserConfig);

    const launcher = path.join(root, "launch-agent-marketplace");
    const pidFile = path.join(root, "target.pid");
    write(launcher, `#!/bin/sh\ncd -- ${shellQuote(repo)}\nprintf '%s\\n' "$$" > ${shellQuote(pidFile)}\nexec ${shellQuote(binary)} "$@"\n`, 0o700);

    // The disposable roots a user-side wipe deletes. The catalog cache ignores
    // XDG_CACHE_HOME and lives under HOME (internal/cache.CacheDir); the
    // ownership state follows XDG_STATE_HOME (internal/ownership).
    return {
      root,
      home,
      repo,
      launcher,
      pidFile,
      registryURL,
      adHocSourceURL,
      env,
      cacheDir: path.join(home, ".cache", "agent-marketplace"),
      stateDir: path.join(xdg, "state", "agent-marketplace"),
      expectedAlphaSkillContent: alphaSkillContent,
      expectedBetaSkillContent: betaSkillContent,
      expectedRepoConfig,
      expectedLocalConfig: `apiVersion: agent-marketplace/v4\nsources:\n  fixture:\n    git: ${registryURL}\n    ref: main\n    path: skills\n    source_harness: claude\nresources:\n  fixture:\n    include:\n      - skill/alpha-skill\n`,
      userLockPath: options.userMarketplaceDrift || options.userMarketplaceRemoved ? path.join(home, ".agents", "lock.yaml") : undefined,
      marketplaceDriftedArchiveDigest: stub?.driftedArchiveDigest,
      marketplaceArchiveDigest: stub?.archiveDigest,
      marketplaceURL: stub?.url,
      marketplaceContentDigest: stub?.contentDigest,
      marketplaceArchiveFetches: stub?.archiveFetches,
      marketplaceSearchRequestCount: stub?.searchRequestCount,
      marketplaceBrowseRequestCount: stub?.browseRequestCount,
      marketplaceWaitForBrowseFirstPage: stub?.waitForBrowseFirstPage,
      marketplaceReleaseBrowseFirstPage: stub?.releaseBrowseFirstPage,
      marketplaceWaitForBrowseLaterPage: stub?.waitForBrowseLaterPage,
      marketplaceReleaseBrowsePages: stub?.releaseBrowsePages,
      orgConfigPath,
      orgLockPath,
      expectedOrgConfig,
      expectedOrgSkillContent,
      marketplaceAcquisitionDataRequestCount,
      marketplaceAcquisitionDataRequestPaths,
      marketplaceDelayNextAcquisition,
      marketplaceDelayedAcquisitionCount,
      removeMarketplaceLatest: stub?.removeLatest,
      removeMarketplaceExactRevision: stub?.removeExactRevision,
      setMarketplaceAdapterFixture: stub ? (doc: any) => stub!.setAdapterFixture(doc) : undefined,
      setMarketplaceAdapterArchiveCorruption: stub ? (corrupt: boolean) => stub!.setAdapterArchiveCorruption(corrupt) : undefined,
      pushRegistryChange: (relativePath, content) => {
        if (options.directorySource) throw new Error("directory sources have no Git registry to advance");
        const workingRegistry = options.adHocSource ? adHocSource : source;
        const bareRegistry = options.adHocSource ? adHocBareRegistry : path.join(registries, "fixture.git");
        if (content === null) {
          git(workingRegistry, env, ["rm", "-r", "--quiet", "--", relativePath]);
        } else {
          write(path.join(workingRegistry, relativePath), content);
          git(workingRegistry, env, ["add", "--", relativePath]);
        }
        git(workingRegistry, env, ["-c", "user.name=TUI QA", "-c", "user.email=tui-qa@example.invalid", "commit", "--quiet", "-m", `Change ${relativePath}`]);
        git(workingRegistry, env, ["push", "--quiet", bareRegistry, "main"]);
      },
      resetPersonalState: () => {
        fs.rmSync(path.join(home, ".agents"), { recursive: true, force: true });
        fs.rmSync(path.join(home, ".factory"), { recursive: true, force: true });
        fs.rmSync(path.join(home, ".claude"), { recursive: true, force: true });
        fs.rmSync(path.join(home, ".cursor"), { recursive: true, force: true });
        fs.rmSync(path.join(home, ".gemini"), { recursive: true, force: true });
        fs.rmSync(path.join(home, ".windsurf"), { recursive: true, force: true });
        fs.rmSync(path.join(home, ".config", "devin"), { recursive: true, force: true });
        fs.rmSync(path.join(home, ".codex"), { recursive: true, force: true });
        fs.rmSync(path.join(home, ".local", "state", "agent-marketplace"), { recursive: true, force: true });
        fs.rmSync(path.join(home, ".cache", "agent-marketplace"), { recursive: true, force: true });
        fs.rmSync(path.join(repo, ".agents"), { recursive: true, force: true });
        fs.rmSync(path.join(repo, ".factory"), { recursive: true, force: true });
        fs.rmSync(path.join(repo, ".claude"), { recursive: true, force: true });
        fs.rmSync(path.join(repo, ".cursor"), { recursive: true, force: true });
        fs.rmSync(path.join(repo, ".gemini"), { recursive: true, force: true });
        fs.rmSync(path.join(repo, ".windsurf"), { recursive: true, force: true });
        fs.rmSync(path.join(repo, ".devin"), { recursive: true, force: true });
        fs.rmSync(path.join(repo, ".codex"), { recursive: true, force: true });
        fs.rmSync(path.join(xdg, "state", "agent-marketplace"), { recursive: true, force: true });
        if (options.firstRun) fs.mkdirSync(path.join(home, ".claude"), { recursive: true, mode: 0o700 });
        if (!options.directorySource) {
          const repoConfigPath = path.join(repo, ".agents", "config.yaml");
          fs.mkdirSync(path.dirname(repoConfigPath), { recursive: true, mode: 0o700 });
          fs.writeFileSync(repoConfigPath, expectedRepoConfig, { encoding: "utf8", mode: 0o600 });
        }
      },
      cleanup: () => {
        stub?.close();
        fs.rmSync(root, { recursive: true, force: true });
      }
    };
  } catch (error) {
    stub?.close();
    fs.rmSync(root, { recursive: true, force: true });
    throw error;
  }
};
