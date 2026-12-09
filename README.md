# Leo

<img src="assets/leo.jpg" alt="Leo the pug" width="160" align="right">

Leo the Pug (`leo-the-pug[bot]`) watches pug-sh's public repos. It keeps everything that needs a person on one board, [Inbox](https://github.com/orgs/pug-sh/projects): every open issue and pull request, security alerts, unreleased changes and proto syncs. It also does the chores that repeat across the SDKs: the proto pin bump, a draft of each release's notes, the SDK versions and compatibility data in the docs, and each SDK release's capture for pug's compatibility check.

Leo never merges anything, and it only edits what it created (its issues, pull requests and comments) plus Inbox items. It covers the public repos in pug-sh that aren't archived or forks, and for `leo docs`, the private docs repo. Every run recomputes from GitHub, so a rerun or a missed run does no harm. The one exception is the compatibility data, which keeps what it learned about each release tag, since tags don't change: a tag already in the data file isn't read again.

## Commands

| Command | Runs | Does |
|---|---|---|
| `leo inbox` | every 15 minutes | Adds every open issue and non-draft pull request to Inbox, fills empty fields, unarchives items reopened since they were archived, and keeps CI current on pull requests. |
| `leo security` | every 15 minutes | Opens one issue per repo and advisory whose Dependabot or OSV-Scanner alerts no pull request covers, an hour after the oldest alert. Closes it once pull requests cover the alerts or none is open. |
| `leo release` | every 15 minutes | Keeps one reminder per repo of the changes on main that ship but aren't released, once the oldest is a day old, with a draft of the release notes. Closes it when a release covers main. |
| `leo docs` | every 15 minutes | Keeps one pull request in pug-sh/docs that moves its install snippets and examples to each SDK's latest release, and updates `src/data/compatibility.json`, the data its compatibility page reads. Closes it once the docs' main has them. |
| `leo doctor` | every 15 minutes | Keeps one "Repo hygiene" issue in this repo listing what the public repos lack: the `pug-sdk` topic on an `sdk-` repo, a `dependabot.yml` that updates each ecosystem monthly with its minor and patch updates grouped, the OSV-Scanner workflow, and Dependabot alerts and security updates. It closes the issue once nothing's left. |
| `leo captures` | every 15 minutes | Carries the capture each SDK release's check keeps into pug, as an `Add <sdk> <version> capture` pull request labeled `sdk-capture`, until pug's main has it. Keeps one `SDK capture import failed` issue in pug while it rejects an artifact. |
| `leo protos plan` | from pug's buf-ci, daily | Lists the SDKs whose `proto/` differs from `buf.build/pugsh/pug:main`. |
| `leo protos sync` | per drifted SDK | Pushes the SDK's codegen to `leo/sync-protos` and opens or updates a `Sync protos to <commit>` pull request. |
| `leo devices` | weekly | Pushes pug's device-name tables, regenerated from Google's list and AppleDB, to `leo/device-names` and opens or updates a `Sync device names` pull request. Closes it once main has the same tables. |
| `leo setup` | by hand | Creates Inbox if it's missing and adds any missing fields, options and views. |

Every command takes `--dry-run`, which prints each write instead of making it, and the text of every issue and pull request it would open. The token comes from `GH_TOKEN`.

If a person closes one of Leo's issues, Leo leaves it closed. It opens a new one only when something changes after the close: a shipped commit for a release reminder, a new alert for an advisory, a new pug commit for a sync failure, or another rejected artifact for a capture import.

## Inbox

| Field | Values | Set by |
|---|---|---|
| Status | Todo, In Progress, Done | Leo sets Todo when it's empty, then the built-in workflows and you |
| Priority | High, Normal | Leo, when it's empty |
| Kind | Issue, PR, Dependabot, Security, Release, Protos | Leo, when it's empty |
| CI | Passing, Failing, Pending | Leo, on every run, for pull requests |

Leo only fills empty fields, so what you set by hand stays. Priority is High for security items, failed proto syncs, and anything opened by someone who isn't an org member, a collaborator or a bot. Kind takes the first rule that matches:

1. **Security**: Leo's security issues, and Dependabot pull requests that fix a Dependabot alert.
2. **Protos**: Leo's `leo/sync-protos` pull requests and its "Proto sync failed" issues.
3. **Release**: Leo's release reminders.
4. **Dependabot**: any other pull request by Dependabot.
5. **PR** or **Issue**: everything else.

Items stay in their repos, so closing or merging works the same from either place. To dismiss an item, archive it: Leo never adds an item back, unless its issue or pull request is reopened after the item was archived.

## Proto syncs

An SDK takes part when it has the `pug-sdk` topic and its Makefile has:

- a `PROTO_COMMIT := <commit>` line
- the `--path` arguments in `PROTO_PATHS` or in the `sync-protos` recipe
- vendored protos in `proto/`
- a `protos` or `codegen` target

Each SDK only drifts, and only gets a pull request, when a proto its `--path` list covers changes. Leo compares the protos themselves, not BSR commits, since pug mints a BSR commit on every push. It skips an SDK whose open pull request, its own or another, already has the protos. Once main or another pull request has them, Leo closes its sync pull request and deletes the branch, unless someone else has committed to it.

`sync.yml` runs in two jobs, because SDK installs and builds run third-party code that could read any secret in its job. The codegen job has no secrets and a read-only token: it sets `PROTO_COMMIT`, runs `make sync-protos` and the codegen target, and uploads the diff and the end of its log. The push job runs no SDK tooling. With an App token for that one SDK, it commits the diff through the API, so the commit is signed, and only on top of a commit on the SDK's default branch. If the branch has commits from someone else, it comments on the pull request instead, and with no pull request open it reports the branch as a failure, since only deleting it lets the sync go on. A pull request that someone else opens from the branch stays theirs: Leo still moves the branch, but never edits or closes their pull request. If main changed `.github/workflows/` since the branch's base, GitHub refuses the force-push, because the App has no Workflows permission. Leo then recreates the branch and links the new pull request from the old one, unless someone else opened the old one, which recreating the branch would close: then it reports a failure. A failure in either job, including a codegen job that hits its time limit, opens a `Proto sync failed` issue in the SDK, which Leo closes after the next successful sync.

The codegen job picks a toolchain from the files at the SDK's root, copied from the SDKs' codegen CI jobs. Each also gets buf 1.73.0, except gradle, whose Makefile builds its own.

| Root file | Toolchain | Setup | Codegen |
|---|---|---|---|
| `Package.swift` | swift | the SDK's `Tools/linux.Dockerfile` container, with `.build` cached | `make docker-protos` |
| `gradlew` | gradle | Gradle and the runner's JDK | `make protos` |
| `pubspec.yaml` | flutter | Flutter stable, `flutter pub get`, protoc, `protoc_plugin` 25.0.0 | `make protos` |
| `go.mod` | go | Go stable | `make protos` |
| `Gemfile` | ruby | Ruby 3.4 with bundler, protoc at the Makefile's `PROTOC_VERSION` | `make protos` |
| `bun.lock` | bun | bun, `bun install --frozen-lockfile` | `make protos` or `make codegen` |

A new SDK in one of these languages only needs the `pug-sdk` topic. A new language needs a setup block in `sync.yml` and a rule in `DetectToolchain`. When an SDK changes its codegen toolchain in CI, change `sync.yml` or its `codegen` entry in `leo.yaml` to match.

## Release notes

A reminder carries a draft of the release notes, collapsed, as Markdown in a code block with a copy button. It sorts the unreleased changes by their titles' conventional-commit type: `feat` under New, `fix` under Fixes, a breaking change (`feat!:`) under Breaking, and `perf`, `revert` and titles without a type under Changes, for you to sort. Dependency bumps, `chore`, `ci`, `docs` and the like, and Leo's proto syncs share one "Also in this release" line. The draft names the next version: a patch release, or for a breaking change a minor release before 1.0 and a major one after, with a new feature making it a minor release from 1.0 on. Its Install line comes from the repo's `install` in `leo.yaml`. A reminder with more than 100 changes has no draft.

## Docs versions

pug-sh/docs names each SDK's version in its install snippets, such as `implementation("sh.pug:android:0.3.0")` and the CDN URL, and in the `$sdkVersion` examples. `leo.yaml` lists each of these pins under the SDK's `docs`, as the text around the version. `leo docs` reads each SDK's latest published release, and when a pin names an older version, it commits the newer one to `leo/sdk-versions` through the API and opens or updates a `Bump SDK versions in the docs` pull request. It never moves a version back. The changelog and upgrade notes on each SDK's page stay a person's to write.

When a pin is no longer in its file, because someone rewrote the snippet or a file moved, Leo opens a `Docs version bump failed` issue in this repo, which is public and on Inbox, and closes it once every pin is found again. When an SDK adds a pin to the docs, add it to `leo.yaml`. The branch and its pull request follow the same rules as the proto and device-name syncs: Leo leaves a branch someone else committed to, comments once for each new set of versions, and closes its pull request once main has the versions.

The same pull request carries `src/data/compatibility.json`, which says which SDK releases work with which pug releases, for the docs' compatibility page. Leo is its only writer. For each release tag of pug, it records whether the server images shipped, the tag's `protocol.json` and the SDK captures tested against it. For each SDK release, from its tags and its registry (`registry` in `leo.yaml`), it records whether it's tagged, published and retracted, and the tag's `protocol.json`, or for a release from before `protocol.json`, the pug release that first shipped the protos its Makefile pins. A tag's facts are read once: a run builds on the copy on `leo/sdk-versions`, or main's without one, reads what's new, and rechecks only what can still change, such as whether images shipped or a release reached its registry. A pull request with no version bumps is titled `Update SDK compatibility data in the docs`, and both kinds list the data's changes. When collecting fails, for instance because a registry is down, the version bumps still go out, the data stays as it was, and Leo opens a `Compatibility data collection failed` issue in this repo, which it closes after the next run that collects.

## Device names

pug names devices from tables it generates: `internal/devicenames/android_gen.go` from Google's list of Play-certified devices, and `internal/devicenames/apple_gen.go` from AppleDB. `devices.yml` refreshes them every Monday in two jobs, as `sync.yml` does for protos. The generate job has no secrets and a read-only token: it runs `make device-names` on pug's main and uploads the diff and the end of its log. The push job runs no pug tooling. With an App token for pug alone, it commits the diff to `leo/device-names` through the API, so the commit is signed, and opens or updates a `Sync device names` pull request.

The pull request's CI runs with pug's secrets, so Leo pushes only data. The diff may only change files named `*_gen.go` in `internal/devicenames/`, each holding nothing but `package devicenames`, one string constant and comments, with no line starting `//go:`, since `go generate` runs such a line even inside a string. Leo commits only on top of a commit on main.

Leo compares tables without their comments, because a branch's Apple table names the AppleDB commit of the run that made it, which moves far more often than the devices do. So a change to comments alone, such as a new AppleDB license notice, waits for the next change to a name. A branch that already has the tables stays as it is while its pull request is open, or after someone closed that pull request at the branch's commit. With neither, as after a run that pushed the branch but couldn't open its pull request, Leo pushes it again and opens one. Once main has them, Leo closes its pull request and deletes the branch, unless someone else has committed to it. If someone has, and the tables differ, Leo comments on the pull request instead of pushing, once for each new set of tables. Someone else's pull request from the branch, and a branch past main's workflow changes, are handled as for protos.

The pull request names the lists' versions from the two lines the generator prints, `Google's list of <Last-Modified date>: <n> models` and `AppleDB at <commit>: <n> identifiers`. When the generate job fails or hits its time limit, or Leo can't push the tables, Leo opens a `Device names sync failed` issue in pug, and closes it after the next good run. The pull request and the issue land on Inbox as Kind PR and Issue, at Normal priority, since a stale table isn't urgent.

## SDK captures

Each SDK's release check keeps what the release sends a pug server as a workflow artifact, `sdk-capture-<sdk>-<version>`, when it passed on a release tag or as a backfill. `leo captures` carries each into pug as `testdata/sdk-captures/<sdk>/<version>/`, where pug's SDK compatibility check replays it against every change. It downloads the artifacts with the App's Actions permission.

For each release whose directory pug's main lacks, Leo carries the newest artifact that passes. It commits the files on top of main through the API, so the commit is signed, to `leo/capture-<sdk>-<version>`, and opens an `Add <sdk> <version> capture` pull request labeled `sdk-capture`, whose body names the artifact it carries. A person merges it once pug's checks pass. While it's open, a newer artifact that passes, such as a backfill run after a capture bug, moves the branch, unless someone else has committed to it: Leo then says so on the pull request instead. Once it's closed, Leo leaves the release out until an artifact newer than the one it carried passes, whether someone closed it or it merged and the capture left main later, as a retired major's captures do. A pug release stops at `pending-captures` while such a pull request is open, unless it's also labeled `capture-deferred`, so Leo puts `sdk-capture` back on its own pull request when it's missing.

The pull request's CI runs with pug's secrets, so Leo takes an artifact only from the SDK repo's own run: a push of the release's tag, `v<version>` or `<version>` as sdk-ios tags, at the tag's commit, or a backfill, a `workflow_dispatch` run on any branch for a release that has a tag. The zip, and the files in it, stay under 1 MiB, as pug requires of a capture. It holds exactly `capture.json`, naming the SDK and version, `descriptors.binpb.gz` and `readable.json`, or for sdk-react-native only `bundles.json`, naming the sdk-android and sdk-ios releases it bundles. Leo keeps one `SDK capture import failed` issue in pug listing each artifact it rejected, its run and why, and any API error, and closes it once a run rejects nothing and fails nowhere. What it quotes from an artifact or a run can't pass for markdown or for Leo's markers.

Artifacts expire after 90 days. If Leo was down longer than that after a release, run the SDK's check again by hand, with `workflow_dispatch` and the version, and Leo carries the new artifact. That's also how an older release's capture gets into pug, and how a wrong one is replaced.

## leo.yaml

Per-repo overrides:

- `unshipped`: paths whose changes don't reach users, for `leo release`. `.github/` never ships, and neither do lockfiles or `package.json` changes confined to `devDependencies` in `pug-sdk` repos.
- `codegen`: the `bun`, `node` and `protoc` versions for an SDK's codegen job, where its CI differs from `sync.yml`'s defaults.
- `install`: how to install a release, with `{version}` where the version goes, for the draft release notes' Install line.
- `docs`: the pins of the SDK's version in pug-sh/docs, for `leo docs`: each a `file` and a `pin`, the text around the version with `{version}` in its place.
- `registry`: where an SDK's releases are published, for the compatibility data: `npm:<package>`, `gem:<gem>`, `pub:<package>`, `maven:<group>:<artifact>`, or `tags` for an SDK whose tags are its releases.
- `before_protocol`: the proto packages that an SDK release from before `protocol.json` uses, which the compatibility page assumes it needs.
- `skip_protos`: leaves an SDK out of proto syncs, for while a branch of its own carries one, or for an SDK whose pin follows another SDK's rather than pug's main, as sdk-react-native's follows the native SDKs it bundles.

At the top level, `compatibility` turns the compatibility data on for `leo docs`, with `file`, its path in pug-sh/docs.

## Workflows

| File | Runs on | Does |
|---|---|---|
| `ci.yml` | push and pull request | `go vet`, `go test ./...` and a gofmt check |
| `inbox.yml` | every 15 minutes, or by hand | `leo security`, `leo release`, `leo docs`, `leo doctor`, `leo captures` and `leo inbox`, never two runs at once. Run it by hand with "setup" checked to run `leo setup` first. |
| `protos.yml` | pug's buf-ci, daily, or by hand | `leo protos plan`, then `sync.yml` for each drifted SDK. A newer run cancels an older one. |
| `sync.yml` | calls from `protos.yml` | the codegen and push jobs for one SDK |
| `devices.yml` | weekly, or by hand | the generate and push jobs for pug's device names |

Each workflow gets an installation token from `actions/create-github-app-token` with the `LEO_CLIENT_ID` variable and the `LEO_PRIVATE_KEY` secret. The workflows that hold a token build Leo without the Actions cache, since the codegen job could write to it.

GitHub turns off a public repo's scheduled workflows after 60 days with no activity. pug's buf-ci turns `inbox.yml`, `protos.yml` and `devices.yml` back on each time it starts `protos.yml`, with this job after its BSR push:

```yaml
  leo:
    needs: buf
    if: github.event_name == 'push' && github.ref == 'refs/heads/main'
    runs-on: ubuntu-latest
    permissions: {}
    steps:
      - uses: actions/create-github-app-token@v3
        id: token
        with:
          client-id: ${{ vars.LEO_CLIENT_ID }}
          private-key: ${{ secrets.LEO_PRIVATE_KEY }}
          owner: pug-sh
          repositories: leo
          permission-actions: write

      - env:
          GH_TOKEN: ${{ steps.token.outputs.token }}
        run: |
          gh api --method PUT repos/pug-sh/leo/actions/workflows/inbox.yml/enable
          gh api --method PUT repos/pug-sh/leo/actions/workflows/protos.yml/enable
          gh api --method PUT repos/pug-sh/leo/actions/workflows/devices.yml/enable
          gh workflow run protos.yml --repo pug-sh/leo
```

The REST call succeeds when a workflow is already on, where `gh workflow enable` fails.

GitHub starts scheduled runs only every 5 to 10 hours, whatever the cron says, so each `inbox.yml` run starts the next. Its `next` job waits out the `inbox-timer` environment's 14-minute wait timer, which holds no runner, then dispatches `inbox.yml` on main with the run's own token, retrying each API call so that a GitHub server error doesn't stop the loop. The schedule only restarts the loop after a run that didn't start another, such as a cancelled one. GitHub recreates a deleted environment without its timer, so `next` fails instead of dispatching when the timer held it under 10 minutes. Disabling `inbox.yml` stops the loop.

## One-time setup

1. **Register the App.** In the org's Settings, under Developer settings, then GitHub Apps, choose New.
   - Name it `Leo the Pug`, set the homepage to `https://github.com/pug-sh/leo`, turn the webhook off, and allow installing it only on this account.
   - Repository permissions, read and write: Contents, Pull requests, Issues and Actions.
   - Repository permissions, read only: Administration, Checks, Commit statuses, Code scanning alerts and Dependabot alerts. Administration lets `leo doctor` see whether Dependabot security updates are on.
   - Organization permissions: Projects read and write, Members read.
   - Leave Workflows unset, so the key can't edit CI in every repo. `leo protos sync` works without it.
   - Upload [pug.sh's logo](https://pug.sh/logo.svg) as the logo, as a PNG trimmed to the pug with a transparent background, and set the badge background color to white. The App page draws the logo at under half the badge's width, so a photo reads poorly there.
   - Generate a private key, and install the App on pug-sh with All repositories.
2. **Add credentials.** Create an org variable `LEO_CLIENT_ID` with the App's Client ID and an org secret `LEO_PRIVATE_KEY` with the `.pem` file, and share both with `leo` and `pug`.
3. **Create the timer.** Before the Inbox workflow first runs, create the `inbox-timer` environment with a 14-minute wait timer, since a run would create it without one:

   ```sh
   gh api --method PUT repos/pug-sh/leo/environments/inbox-timer -F wait_timer=14
   ```
4. **Create the board.** Run the Inbox workflow by hand with "setup" checked. Then make Inbox public in its settings, since GitHub only lets a person change a project's visibility. In Inbox, also turn on the built-in workflows Item reopened and Auto-archive items, with the filter `is:closed updated:<@today-2w`. Set the Board view's columns to Status and its swimlanes to Priority, and group the By repo view by Repository. The API can't set either.

## Running locally

```sh
gh auth refresh -s project
go build ./cmd/leo
GH_TOKEN=$(gh auth token) ./leo inbox --dry-run
```

`leo protos plan` needs buf; pass `--buf` if it isn't on your `PATH`. Local runs act as you rather than as Leo, so use `--dry-run`: Leo only trusts issues that `leo-the-pug[bot]` opened.

## Development

`go test ./...` covers Kind and Priority, picking the release tag, unreleased commits on a fixture git repo, the Makefiles of the current SDKs, grouping alerts by advisory, comparing tables without their comments, and the commands themselves, run in dry-run mode against recorded API responses.

The code is in `cmd/leo` and `internal/`: `gh` for GitHub (REST through go-github, GraphQL through githubv4), `syncpr` for the branch, pull request and failure issue that proto and device-name syncs share, and one package for each of `inbox`, `security`, `release`, `doctor`, `protos` and `devices`.
