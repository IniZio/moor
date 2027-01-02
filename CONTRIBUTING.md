# Contributing

## Before a pull request

```sh
make setup   # once, installs the pinned lint and audit tools
make test-changed   # while you work: the tests of what you changed since origin/develop, and a line on what it left for GitHub
make check   # lint, audit and unit tests, no Docker or Postgres, run side by side
make ci      # the same gate as CI, its phases run side by side
make terms   # in seconds: words TERMS.md retires in text people read, with the term to write; check and ci run it first
```

`make ci` runs what it can find on your machine.

- With a Docker daemon it also runs `make test-store`, which starts a Postgres container, and `make test-docker`, which builds the images and starts real containers. Set `MOOR_SKIP_DOCKER_TESTS=1` to skip the second. CI does.
- Set `MOOR_TEST_POSTGRES_DSN` to use your own Postgres for the store tests instead of Docker. Its role must be allowed to create databases: the first test migrates one template database and every test gets a copy of it (`pgtest.DSN`), so a test pays for a file copy and not for the migrations. While other tests run, the database a finished test leaves is emptied (its rows deleted, its sequences set back) and given to the next `pgtest.DSN`, so most tests pay for neither; one a test gave another shape, or that still has a connection open, is dropped instead, and the last database given back drops the spares.
- With `helm` installed it also lints and tests the chart.
- On a shared host, `make ci`, `make check`, `make lint`, `make test`, `make test-docker` and `scripts/with-postgres.sh` queue for one of 3 host-wide slots, taken with `flock` on files in `/tmp/host-slots`, the directory the other repos on the host use too. A waiting run prints what it waits for, and a started one prints how long it waited, so count that wait in any timeout around it. Set `HOST_SLOTS` (or `MOOR_HOST_SLOTS`) to change the 3, and `HOST_SLOT_DIR` (or `MOOR_SLOT_DIR`) to change the directory. `make ci` runs 4 phases and 4 Docker tests at once in its one slot. Set `CI_JOBS` and `MOOR_TEST_PARALLEL` to change either. The command in a slot runs at the lowest CPU priority (`nice -n 19`), so tasks on the same host get the processors first; set `HOST_SLOT_NICE=0` (or `MOOR_HOST_NICE=0`) on a machine that is not shared. A direct heavy command on a shared host, such as `go build` or `go vet`, goes through `sh scripts/host-slot.sh` to get the slot and the priority.
- `make test-docker RUN='TestA|TestB'` builds the images and runs only the named Docker tests, for the tests a change touches. Run the full `make ci` once before you push.
- Inside a moor Box, `make test-docker` builds the Box and desk images with uid 1000, since the Box's rootless Docker has 65536 ids, and runs the tests in that Docker's network. Tests of Box sleep, the memory guard and `docker top` fail there, since that Docker has no cgroups, so name the tests you need with `RUN`. The images and their build cache took 13 GB.
- `make test-docker SHARD=1/5` runs the first of five parts of the Docker tests. The last part holds TestBoxPhone alone and the other four split the rest by test name. CI runs the parts a change reaches on one runner each (see below), each building its task images from the layers the last develop release pushed to ghcr.io when the Dockerfiles did not change.
- `make ci` is three parts, `make ci-static` (terms, generated files, audit, lint, chart), `make ci-unit` and `make ci-store`. CI runs them on three runners and its `ci` job is red when any part is. Put a new check in `CI_STATIC`, `CI_UNIT` or `CI_STORE` in the Makefile.
- Where each check runs. `RACE=0` runs the unit, store and Docker tests without the race detector, and `RACE` is 1 unless you set it, so your `make ci` and `make check` still race. A pull request runs `ci-static`, `ci-unit` and `ci-store` with `RACE=0`, which is all the required `ci` job waits for, plus the Docker shards its change reaches. Every push to develop runs the same `ci.yaml` jobs with the race detector on and all five Docker shards, so a race or a Docker failure that a pull request did not run shows as a red run on the merge commit in the Actions tab, with no bot or comment. A newer push to develop cancels the Docker shards of the push before it, so develop holds at most five runners for them and the newest commit carries their verdict. `ci-cache.yaml` still runs `ci-static` there, and fills the caches for both.
- `scripts/docker-scope.sh BASE` prints which Docker work a change needs: `none`, `shards` (shards 1 to 4), `phone` (shard 5, which holds TestBoxPhone alone) or `both`, and `--why` says which path decided it. A pull request runs its first job, `docker-scope`, on the merge commit against the base (`HEAD^1`), and `test-docker-shard` runs the shards it lists. `make test-changed` prints the same verdict on its last line, and `test-docker` is green when the shards that did not run were left out by design. The rules are in `scripts/docker-scope.sh`, and `scripts/docker-scope.pkgs` lists the packages each one reaches, from `go list -deps -test` over `DOCKER_TEST_PKGS`, the commands those tests build with `go build` and the commands `make binaries` puts in the images. A package the Docker tests only build into a binary they start (`built` in the file, the portal and what it imports) counts as none on a pull request, and so does `internal/domain` (`wait` in the file, the `WAIT` list in the script), which every package imports. The push to develop runs every shard for both. A package the file does not name, and a path no rule names, counts as both. `make lint-selftest` fails when the file is stale, and `sh scripts/docker-scope.sh --derive > scripts/docker-scope.pkgs` rewrites it. Only a change to `images/phone`, `images/box/phone` or `phone_test.go` skips shards 1 to 4. A change that reaches none of what the Docker tests import, build or run (documentation, the chart, lint, the other scripts) skips all five. `internal/web`, `cmd/portal` and what only they import count for shards 1 to 4 because the e2e tests build and run the portal, and `internal/domain`, `internal/wire`, `internal/proxy` and `internal/adapter/docker` count for the phone shard.
- CI splits the slow parts over more runners. `make ci-unit UNIT_PART=heavy` runs the `UNIT_HEAVY` packages, whose tests `go build` the binaries they start, after one `go build ./...` that fills the build cache for them, and `UNIT_PART=light` runs the other packages. `make ci-store STORE_SHARD=1/4` runs the first of four parts of the store and portal tests, each test in the part its name hashes to (`scripts/test-slice.sh`). A part fails when it holds no test or did not run one of its own, and `scripts/ci-matrix-check.sh`, run by `make lint-selftest`, fails when a matrix in `ci.yaml` leaves a part out. Without those variables each target runs whole, so `make ci` still runs everything.
- The CI jobs start from the Go build cache of the last develop push. `.github/workflows/ci-cache.yaml` builds what `ci-static` (`make ci-static`) compiles, what the pull request's test jobs compile without the race detector (`make warm RACE=0`) and what the develop run compiles with it (`make warm`), on every push to develop, and saves the module, build and golangci-lint caches. `.github/actions/go-cache` restores the newest of them in the CI jobs, which never save, because a pull request can restore the caches of its base branch and not those of another pull request. A cache miss builds from cold, as before. Put a new compile-heavy check in the job that runs it and in the warm target that mirrors that job.
- `make test-changed` tests the Go packages that hold a changed file (only the changed test files' tests when nothing else changed there, and only the tests that reach the change when a test map of the package exists, see The test map) and runs the one cheap check for other kinds of file, and `RUN='TestA|TestB'` narrows it and names Docker tests to run through `make test-docker`. GitHub runs the whole suites after you push, so for an agent `make test`, `make check`, `make ci`, `make ci-unit`, `make ci-store`, `make test-store`, `make test-no-portal` and `make test-docker` refuse unless a narrowing variable (`RUN`, `SHARD`, `UNIT_PART`, `STORE_SHARD`) or `WHOLE='reason in words'` is set. A person at a terminal and GitHub are never refused, and `scripts/agent-test-guard.sh` gives the same verdict on a command line for a PreToolUse hook.
- `make test-quick` is for iteration, and `make ci` stays the gate. It runs `go test ./...` with Go's test cache on and no `-race` against a Postgres container named `moor-test-pg` on port 55432, which stays up and which every worktree shares, so only the packages your change reaches run again. `QUICK_PKGS='./internal/web/...'` narrows it, `./e2e` and `./internal/adapter/docker` always run because they build binaries the cache cannot see change, and `docker rm -f moor-test-pg` removes the container.
- A failed `make test-docker` keeps its full log in a temporary file and prints the path. A passing run deletes it.

## The test map

`make test-changed` runs the tests that reach what you changed, not every test of the package, once a test map of the package exists. `make test-map` builds it. With no usable map the command behaves as it did before and runs every test of each changed package. The design has four parts and the first is the only one that knows Go, so another project or language can reuse the rest.

1. **Collect.** `internal/testimpact/gotest` builds the package's tests once with coverage on for every package of the module (`-coverpkg`), then runs each test alone in its own process and records the cover blocks it ran. It also records the scopes of the source (each function, declaration, method and test) with the names each one declares and mentions, the path-like strings it holds and the files it embeds. `make test-map` does this for `MAP_PKGS` (default `./cmd/portal ./internal/web ./internal/adapter/store ./internal/domain`), one process per core, and prints the time. On an 8-core VM with a warm build cache the four packages take about 3 minutes (portal 2 minutes, web 30 seconds, store 12 seconds, domain 4 seconds). An agent has to pass `MAP_PKGS`, as with the other narrow targets.
2. **Store.** One gzip JSON file per package and commit, `<package with / as _>@<sha>.map.gz`, in `$MOOR_TEST_MAP_DIR`, else `$XDG_CACHE_HOME/moor/test-map`, else `~/.cache/moor/test-map`, shared by every worktree like the Tailwind binary. The four newest maps of a package are kept (`MOOR_TEST_MAP_KEEP`). The tool is built into `bin/` of that directory under a name that holds a checksum of its source. `scripts/test-map.sh find ./pkg` prints the map to use: the newest whose commit HEAD descends from, else any whose commit exists in this clone. A map older than HEAD is fine, because the lines changed between the map's commit and your base count as changed too, translated to the map's line numbers through `git diff`. A map a develop workflow built and saved can be unpacked into the same directory.
3. **Select.** `internal/testimpact` is language-neutral. A change is a set of line spans, names, paths and tests. A test is selected when it ran a cover block on a changed line, or ran in a scope that mentions a changed name on the line that mentions it, or is new or changed itself, or did not pass when the map was built (skipped and failing tests always run), or lives in a scope that reads a changed non-Go file. `testimpact select -explain` prints the changes that selected the most tests.
4. **Fall back.** What the map cannot see runs the whole package, and the last line of `make test-changed` says why. The rules, each with the reason:
   - `go.mod` or `go.sum` changed: the dependency graph moved.
   - A `.templ` file changed without its `_templ.go`: the generated code is stale, so no line maps to it.
   - A package clause, a `//go:` directive other than generate and embed, a `// +build` line, or a blank or dot import other than `_ "embed"` changed: build tags and import side effects change what compiles and runs, whatever a test covers.
   - An import of a package of the module that the map does not know: no test was measured against it.
   - A Go file of the package has no entry in the map, or does not parse.
   - An `init` function, or `TestMain`, was added, removed or changed: it runs before every test and no single test owns it.
   - A package-level variable whose initializer is not inert changed (inert is literals, composite literals, function literals and calls of pure standard-library functions and conversions): the initializer runs at start-up in every test, so its coverage says nothing about who depends on its value.
   - A struct or interface became another kind of type.
   - A method whose name an interface of the module declares, or that the standard library calls by name (`Error`, `String`, `MarshalJSON`, `Read`, `Write`, `Render` and so on, the list is `dynamicMethods` in `gotest/scopes.go`), was added or removed: adding it changes which code a call reaches without any line of the caller changing.
   - A package-level name was added that shadows a Go builtin: it changes the meaning of existing lines.
   - A changed line lies in no scope the map knows: for example a line in the package header.
   A changed constant, variable, struct field, interface method or test helper does not fall back. It becomes a name, and every scope that mentions that name on a line a test ran selects the tests that ran that line. A scope that is itself a declaration passes the name on to the scopes that mention what it declares. A changed non-Go file (embedded files, `testdata`, SQL, templates, scripts) selects the scopes that embed it or hold a string literal that ends with its path, and every scope that walks the real file system: any scope of a test file that reads a directory, opens one with `os.DirFS` or runs a program it names in a string (`exec.Command("sh", ...)`, not git and not a program named by a variable), and any other scope that calls `Walk`, `WalkDir` or `Glob`. Code that opens a folder it is handed does not count, because the test that hands it a repository path spells that path.

The safety rules: a selection is only ever narrower than the package when the map positively knows every changed line, a map that is missing, unreadable or in another format is ignored, a package that selects every test runs as a plain `go test`, and `RUN` still overrides the selection. The tests of `internal/testimpact`, `scripts/test-map-selftest.sh` and `scripts/test-map-mutants.sh PKG COUNT SEED` hold the proof: the last changes COUNT random functions and constants of PKG one at a time in a throwaway worktree, runs the whole package, and fails when a test fails that the selection left out.

What the map does not see, and no rule covers yet: a struct value printed with `%v` or compared with `reflect.DeepEqual` when another type's field changed, a method called by name through reflection or a template, and a method name that no interface declares and the dynamicMethods list lacks. Review those by running the whole package with `make test-changed RUN=.` when you change such a thing.

| Part | This repository | pytest-testmon | Jest `--findRelatedTests` | Bazel and Nx affected |
| --- | --- | --- | --- | --- |
| Collect | per-test cover blocks plus a scope table, `make test-map` | per-test coverage in `.testmondata`, kept while tests run | static import graph from the changed files, nothing recorded | the declared build graph, nothing recorded |
| Store | gzip file per package and commit in a shared cache directory | one SQLite file in the project | none | the remote cache of action results |
| Select | tests that ran a changed block or mention a changed name | tests whose recorded files or checksums changed | tests that import a changed file, directly or not | targets that depend on a changed target |
| Fall back | whole package for what coverage cannot see, listed above | reruns what it cannot map, such as changed config files | runs everything with `--onlyChanged` off | a changed build file or toolchain rebuilds all |

The selection is finer than an import graph and as exact as the coverage that built it, and it costs a collection run that a develop workflow can do once per merge. A workflow that does it, to add under `.github/workflows/` (not added by this change):

```yaml
name: test-map
on:
  push:
    branches: [develop]
jobs:
  map:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with: { fetch-depth: 0 }
      - uses: ./.github/actions/go-cache
      - run: MOOR_TEST_MAP_DIR=$RUNNER_TEMP/test-map make test-map
      - uses: actions/upload-artifact@v4
        with:
          name: test-map-${{ github.sha }}
          path: ${{ runner.temp }}/test-map/*.map.gz
          retention-days: 14
```

and to fetch the newest one for a clone: `gh run download --name test-map-<sha> --dir "${MOOR_TEST_MAP_DIR:-$HOME/.cache/moor/test-map}"`.

## Generated files are committed

Templates in `internal/web` generate the `*_templ.go` files. Run `make generate` after you edit a `.templ` file and commit the result. `make ci` fails on a stale one.

`internal/web/static/app.css` is built from `internal/web/ui/app.css` and the templates, and git ignores it, so pull requests that change classes do not conflict on it. `make generate`, `make test`, `make lint` and the portal image build it when it is stale. A plain `go test ./internal/web/` builds it first when it is missing (`TestMain` runs `make internal/web/static/app.css`); run `make generate` once on a fresh clone before `go run`, or the portal serves no stylesheet. A new worktree needs `make generate` once before a bare `go test ./cmd/portal/...`, which serves the stylesheet; `make test`, `make test-store` and `scripts/test-store.sh` build it themselves. The first build downloads the pinned Tailwind binary into `.tools/`, which git ignores.

The bundled editor, terminal, htmx and fonts under `internal/web/static` are committed too. `make assets` rebuilds them and needs Node and npm.

## Web styling

- Style with Tailwind utility classes and the tokens in `internal/web/ui/app.css`: colours, type sizes, spacing, radii and control heights. Do not write a hex colour, a `px` or `rem` length or an arbitrary value such as `p-[13px]` in a class. `TestTemplatesTakeEveryColourAndLengthFromTheTheme` fails on one. Add a token to `ui/app.css` when the design needs one.
- There is no hand-written stylesheet. `ui/app.css` holds the tokens, the reset and the few rules for markup a library builds (the editor inside `.cm-host`); `TestStyleCSSStaysGone` fails if `static/style.css` returns.
- Tests find elements by id, role or aria attribute, never by class, so a restyle does not break them.

## Portal browser code

A script under `internal/web/static` is a behaviour. The template puts `data-behaviour="name"` on an element. The script registers `moor.behaviour('name', (el) => ...)` with the registry in [behaviours.js](internal/web/static/behaviours.js). The registry binds it whenever htmx puts that element in the page. It runs the cleanup function the behaviour returns when htmx removes the element.

- State the server owns (tabs, routes, lists, sentences) is rendered into attributes. A script reads the attribute and never copies the fact.
- A script learns a server outcome from an `HX-Trigger` response event. It never matches a request path.
- A script never binds once at load to a fixed id. Look parts up inside `el` and attach listeners to `el`.
- htmx, its extensions and the scripts that protect open work through a redraw load as one file, `/static/core.js`. [corescript.go](internal/web/corescript.go) lists them.
- `TestEveryPortalScriptIsABehaviour` fails for a script that is not a behaviour.

## Commits

Use a conventional subject, `type(scope): subject`. Keep it at 72 characters or fewer and write it in the imperative. Leave out the body. Visible text uses the words in [TERMS.md](TERMS.md). `.house-rules.json` makes house-rules reject a commit that breaks this.

## Pull request body

house-rules also checks the body of a pull request.

- Use only these `##` headings, in this order. Empty ones can go, except `Why` and `Scope`.
  `Why`, `What changed`, `Scope`, `Tradeoffs`, `Blast Radius`, `Verification`, `Review tier`.
- `Why` takes one to three sentences. `What changed` takes one to three bullets.
- The body holds at most 200 words. Fenced code, images and `<details>` blocks do not count.
- A sentence has at most 25 words. Do not join clauses with `;` or a colon.
- Do not write a bare `path:line` or a backticked path. Link to a commit-pinned permalink.
