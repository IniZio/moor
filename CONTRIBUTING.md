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
- On a shared host, `make ci`, `make check`, `make lint`, `make test`, `make test-docker` and `scripts/with-postgres.sh` queue for one of 2 host-wide slots, taken with `flock` on files in `/tmp/moor-test-slots`. A waiting run prints what it waits for, and a started one prints how long it waited, so count that wait in any timeout around it. Set `MOOR_HOST_SLOTS` to change the 2. `make ci` runs 4 phases and 4 Docker tests at once in its one slot. Set `CI_JOBS` and `MOOR_TEST_PARALLEL` to change either. The command in a slot runs at the lowest CPU priority (`nice -n 19`), so tasks on the same host get the processors first; set `MOOR_HOST_NICE=0` on a machine that is not shared. A direct heavy command on a shared host, such as `go build` or `go vet`, goes through `sh scripts/host-slot.sh` to get the slot and the priority.
- `make test-docker RUN='TestA|TestB'` builds the images and runs only the named Docker tests, for the tests a change touches. Run the full `make ci` once before you push.
- `make test-docker SHARD=1/5` runs the first of five parts of the Docker tests. The last part holds TestBoxPhone alone and the other four split the rest by test name. CI runs the parts a change reaches on one runner each (see below), each building its task images from the layers the last develop release pushed to ghcr.io when the Dockerfiles did not change.
- `make ci` is three parts, `make ci-static` (terms, generated files, audit, lint, chart), `make ci-unit` and `make ci-store`. CI runs them on three runners and its `ci` job is red when any part is. Put a new check in `CI_STATIC`, `CI_UNIT` or `CI_STORE` in the Makefile.
- Where each check runs. `RACE=0` runs the unit, store and Docker tests without the race detector, and `RACE` is 1 unless you set it, so your `make ci` and `make check` still race. A pull request runs `ci-static`, `ci-unit` and `ci-store` with `RACE=0`, which is all the required `ci` job waits for, plus the Docker shards its change reaches. Every push to develop runs the same `ci.yaml` jobs with the race detector on and all five Docker shards, so a race or a Docker failure that a pull request did not run shows as a red run on the merge commit in the Actions tab, with no bot or comment. `ci-cache.yaml` still runs `ci-static` there, and fills the caches for both.
- `scripts/docker-scope.sh BASE` prints which Docker work a change needs: `none`, `shards` (shards 1 to 4), `phone` (shard 5, which holds TestBoxPhone alone) or `both`, and `--why` says which path decided it. A pull request runs its first job, `docker-scope`, on the merge commit against the base (`HEAD^1`), and `test-docker-shard` runs the shards it lists. `make test-changed` prints the same verdict on its last line, and `test-docker` is green when the shards that did not run were left out by design. The rules are in `scripts/docker-scope.sh`, and `scripts/docker-scope.pkgs` lists the packages each one reaches, from `go list -deps -test` over `DOCKER_TEST_PKGS`, the commands those tests build with `go build` and the commands `make binaries` puts in the images. A package the Docker tests only build into a binary they start (`built` in the file, the portal and what it imports) counts as none on a pull request, and so does `internal/domain` (`wait` in the file, the `WAIT` list in the script), which every package imports. The push to develop runs every shard for both. A package the file does not name, and a path no rule names, counts as both. `make lint-selftest` fails when the file is stale, and `sh scripts/docker-scope.sh --derive > scripts/docker-scope.pkgs` rewrites it. Only a change to `images/phone`, `images/box/phone` or `phone_test.go` skips shards 1 to 4. A change that reaches none of what the Docker tests import, build or run (documentation, the chart, lint, the other scripts) skips all five. `internal/web`, `cmd/portal` and what only they import count for shards 1 to 4 because the e2e tests build and run the portal, and `internal/domain`, `internal/wire`, `internal/proxy` and `internal/adapter/docker` count for the phone shard.
- CI splits the slow parts over more runners. `make ci-unit UNIT_PART=heavy` runs the `UNIT_HEAVY` packages, whose tests `go build` the binaries they start, after one `go build ./...` that fills the build cache for them, and `UNIT_PART=light` runs the other packages. `make ci-store STORE_SHARD=1/4` runs the first of four parts of the store and portal tests, each test in the part its name hashes to (`scripts/test-slice.sh`). A part fails when it holds no test or did not run one of its own, and `scripts/ci-matrix-check.sh`, run by `make lint-selftest`, fails when a matrix in `ci.yaml` leaves a part out. Without those variables each target runs whole, so `make ci` still runs everything.
- The CI jobs start from the Go build cache of the last develop push. `.github/workflows/ci-cache.yaml` builds what `ci-static` (`make ci-static`) compiles, what the pull request's test jobs compile without the race detector (`make warm RACE=0`) and what the develop run compiles with it (`make warm`), on every push to develop, and saves the module, build and golangci-lint caches. `.github/actions/go-cache` restores the newest of them in the CI jobs, which never save, because a pull request can restore the caches of its base branch and not those of another pull request. A cache miss builds from cold, as before. Put a new compile-heavy check in the job that runs it and in the warm target that mirrors that job.
- `make test-changed` tests the Go packages that hold a changed file (only the changed test files' tests when nothing else changed there) and runs the one cheap check for other kinds of file, and `RUN='TestA|TestB'` narrows it and names Docker tests to run through `make test-docker`. GitHub runs the whole suites after you push, so for an agent `make test`, `make check`, `make ci`, `make ci-unit`, `make ci-store`, `make test-store`, `make test-no-portal` and `make test-docker` refuse unless a narrowing variable (`RUN`, `SHARD`, `UNIT_PART`, `STORE_SHARD`) or `WHOLE='reason in words'` is set. A person at a terminal and GitHub are never refused, and `scripts/agent-test-guard.sh` gives the same verdict on a command line for a PreToolUse hook.
- `make test-quick` is for iteration, and `make ci` stays the gate. It runs `go test ./...` with Go's test cache on and no `-race` against a Postgres container named `moor-test-pg` on port 55432, which stays up and which every worktree shares, so only the packages your change reaches run again. `QUICK_PKGS='./internal/web/...'` narrows it, `./e2e` and `./internal/adapter/docker` always run because they build binaries the cache cannot see change, and `docker rm -f moor-test-pg` removes the container.
- A failed `make test-docker` keeps its full log in a temporary file and prints the path. A passing run deletes it.

## Generated files are committed

Templates in `internal/web` generate the `*_templ.go` files. Run `make generate` after you edit a `.templ` file and commit the result. `make ci` fails on a stale one.

`internal/web/static/app.css` is built from `internal/web/ui/app.css` and the templates, and git ignores it, so pull requests that change classes do not conflict on it. `make generate`, `make test`, `make lint` and the portal image build it when it is stale. A plain `go test ./internal/web/` builds it first when it is missing (`TestMain` runs `make internal/web/static/app.css`); run `make generate` once on a fresh clone before `go run`, or the portal serves no stylesheet. A new worktree needs `make generate` once before a bare `go test ./cmd/portal/...`, which serves the stylesheet; `make test`, `make test-store` and `scripts/test-store.sh` build it themselves. The first build downloads the pinned Tailwind binary into `.tools/`, which git ignores.

The bundled editor, terminal, htmx and fonts under `internal/web/static` are committed too. `make assets` rebuilds them and needs Node and npm.

## Web styling

- Style with Tailwind utility classes and the tokens in `internal/web/ui/app.css`: colours, type sizes, spacing, radii and control heights. Do not write a hex colour, a `px` or `rem` length or an arbitrary value such as `p-[13px]` in a class. `TestTemplatesTakeEveryColourAndLengthFromTheTheme` fails on one. Add a token to `ui/app.css` when the design needs one.
- There is no hand-written stylesheet. `ui/app.css` holds the tokens, the reset and the few rules for markup a library builds (the editor inside `.cm-host`); `TestStyleCSSStaysGone` fails if `static/style.css` returns.
- Tests find elements by id, role or aria attribute, never by class, so a restyle does not break them.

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
