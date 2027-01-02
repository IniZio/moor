# Task images

`make images` builds the four images a task runs on, tagged `moor-fresh-{box,desk,relay,proxy}:dev`. The phone image
is built by `make release-images`, by `make test-docker` beside the four when the run holds TestBoxPhone, and by that
test when its tag is absent. After a build, `make images` prunes build cache unused for 48 hours (`KEEP_BUILD_CACHE=1` skips it). `make clean-images` removes `moor-fresh-*` images of other tags that no container uses (`DRY=1` lists them).
`internal/adapter/docker` starts them. Builds use the host network, as the Box's own Docker
needs no proxy at build time. Base images are pinned by digest and downloaded tools by version
and checksum.

| Image | Runs as | What it is |
|---|---|---|
| box | Box | Rootless Docker in Docker on Debian trixie-slim with the project tools, including perl, which some repositories' setup scripts run, and the Noto Color Emoji font (10 MiB), which the browser needs to draw emoji. The agent can install system packages with `apt-get`. sshd on port 2222 takes the desk's commands and a person's `ssh` that `moor ssh --stdio` carries through the portal and a `docker exec`, so no port is published. That exec joins `ssh-relay`, which the runner copies into `~/.moor` on the first such `ssh`. The relay keeps the connection to sshd when the path to it is cut, so the same `ssh` carries on once it is back. Where no relay answers, or the `moor` command is older, the exec is socat and a cut ends the `ssh`. A session with no command starts its shell in /workspace, and sftp runs through the same forced shell. The agent's browser runs headed on one display, Xvfb `:0` at 1920x1080, which shows a desktop: openbox, a tint2 panel at the bottom with launchers for Browser, Terminal (the agent's shell in /workspace), Files, Text Editor and Image Viewer, a task list and a clock, a wallpaper hsetroot paints on the root window, and idesk's desktop icons for /workspace and the same five apps. idesk is Debian's package rebuilt with `desktop/idesk-fork.patch`: unpatched, the original idesk process becomes the program an icon launches, so `box-desktop` watched that program and started a second idesk when it ended. PCManFM is the file manager only: with its desktop window up, a phone resumed from the state a booted phone saved kept a frozen picture in its window. Openbox maximises Chromium above the panel with no frame, keeps the phone frameless, and frames every other window so a person can move it. The phone takes the right edge and the browser narrows beside it until the phone stops. `~/.agent-browser/config.json`, `DISPLAY=:0` and `AGENT_BROWSER_NO_XVFB=1` keep it there. A viewer reads the display with `socat STDIO EXEC:"x11vnc -inetd ..."` through exec, so no port listens. The runner's ready probe runs `box-ready`, which succeeds once the inner Docker answers and `box-desktop` has seen the desktop drawn at this boot: openbox runs and the panel shows, so a browser opened the moment the Box is ready fills the display above the panel and a click on it counts. `box-entry.sh` starts `box-desktop` once Xvfb's socket is there, however long Xvfb takes on a loaded machine, so a slow display makes ready later and never leaves a Box with no window manager. `box-desktop` waits for the display to answer, starts each desktop program again, up to 5 starts, when it exits within 10 s of starting, and logs every exit with its status. It keeps its output and Xvfb's in `/run/user/<uid>/desktop.log`, and `box-ready` of a Box that is not ready prints nothing, but with `BOX_READY_WHY` set it prints to stderr which condition is missing and, for the desktop, the processes, the window manager, the panel and the end of that log: the runner sets it on its last probe alone, so the probes before it stay cheap. The desktop icons are no part of ready, and a panel closed or an icon moved later leaves a Box ready, since Up probes a running Box again. A Box made from an image without `box-ready`, stopped and started again, is ready on the inner Docker alone. |
| desk | desk | herdr-core, the terminal host, with the harness launcher, a shell wrapper and `publish`, cmd/publish built by make images: the command that posts the agent's result page. |
| relay | relay | Plain HTTP relay to the Box egress proxy, and a DNS server that answers every name with one redirect address. |
| phone | in the Box's own Docker | The Android emulator, platform-tools and an AOSP Android 36 system image with an AVD `moor` on a Pixel 6 profile, started by the Box's `phone` command. Tagged by images/phone/VERSION, not by release. |
| boxhost | Box pod on Kubernetes | Docker in Docker for a pod of the team cluster, with `privileged: true` and `hostUsers: false`. The pod's cgroup belongs to host root, which is nobody inside the pod, so `runc-rl` wraps runc: on `create` and `run` it deletes `linux.cgroupsPath` and `linux.resources` from the bundle's config.json and runs runc with `--rootless=true`. Other calls pass through. dockerd runs with it as the default runtime, data root `/var/lib/docker` (mount the pod's volume there) and the unix socket. Limits per container are gone, so one Box runs per pod and the pod's limit bounds it. Built by `make release-images`, not by `make images`. |
| boxvm | guest of a vmhost pod's VM | The boxhost image with kmod, iproute2, socat, resize2fs and the network, filesystem and vsock modules of Ubuntu's 7.0.0-38-generic kernel, whose vmlinux it keeps in /boot (cloud-hypervisor's own kernel has no netfilter or bridge, which dockerd needs). Both .debs are pinned by checksum. `/sbin/moor-init` is PID 1 under docker-init: it loads the modules, grows the filesystem to the disk, sets 192.168.249.2 with the pod at .1, starts `boxhost-entry.sh` with plain runc as the default runtime and carries vsock port 2375 to dockerd's socket with socat. The other vsock ports each do one job per connection. Port 2376 sets the guest's clock to the epoch second it reads, after a restore. Port 2377 runs `fstrim /`. Port 2378 tells the root filesystem's block size, blocks and available blocks, then the disk's sectors. Port 2379 runs `resize2fs` on the disk. `-t 86400` keeps a half-closed connection open, since socat's default 0.5 s lost the output of a `docker run` whose client had closed its side. The ACPI power button stops dockerd, remounts / read-only and powers off. An image step of vmhost, pushed so vmhost can build from it. Built by `make release-images`, not by `make images`. |
| vmhost | Box pod on Kubernetes | cloud-hypervisor v53.0, pinned by checksum, with the boxvm kernel, boxvm as a zstd ext4 disk, the static Docker client and cmd/vmhost, built by `make vmhost-binary`. `moor-vmhost` sets up tap0 with MASQUERADE, unpacks the disk into `-dir` (the pod's volume) when absent and grows it to `-disk-size`, boots the VM with `image_type=raw` and a hybrid vsock socket, and carries 127.0.0.1:2375 to the guest's port 2375 with the `CONNECT 2375` handshake, so the runner's port-forward is unchanged. `moor-vmhost ready` is the readiness probe: a docker ping through that relay. 5 minutes after a start and every hour it has the guest run `fstrim`, which punches holes in the disk file, then trims the volume itself. `moor-vmhost trim` does both at once. Every 5 s it looks at the volume's size. When the volume is larger it grows the disk file, the VM's disk and the guest's filesystem while the guest runs. A trim and a grow wait for each other. `moor-vmhost disk` prints the guest's size and free bytes and the volume's size as JSON, which the runner reads. On SIGTERM it presses the VM's power button and kills it after `-grace` (25 s). The runner sizes the pod from the guest (`-memory`, `-cpus` args; limit = guest + page tables + measured overhead). The pod needs /dev/kvm, /dev/net/tun and NET_ADMIN, SYS_ADMIN and SETFCAP, not privileged. Built by `make release-images`, not by `make images`. |
| runner | runner pod on Kubernetes | cmd/runner built by make binaries, with the static Docker client and kubectl, pinned by version and checksum, and no root. It runs `-provider kube`, reaching each Box pod's dockerd on 127.0.0.1:2375 through `kubectl port-forward`. Built by `make release-images`, not by `make images`. |
| box-pod | Box pod on Kubernetes | The box image built from images/box with `BOX_UID=1000` and `BOX_SUBUID=1001:64535`, so every id fits a pod's 65536 (a Docker host's Box keeps uid 2000000000, which no host person has). Built by `make release-images`, not by `make images`. |
| desk-pod | desk pod on Kubernetes | The desk image built from images/desk with `BOX_UID=1000`, for the same reason. Built by `make release-images`, not by `make images`. |
| proxy | Box egress proxy, desk proxy | cmd/proxy, built by make images: elazarl/goproxy with the task's live policy from the portal. |

## Why it is built this way

- **Releases keep the digests of layers that did not change.** A CI runner starts with no layers. Every `RUN` step ran
  again and wrote new file times, so an unchanged Dockerfile gave the registry 1 GB of new digests. Each host then
  pulled them all again. `make release-images` caches each image's layers in its own repository, under the tag
  `buildcache`, and pushes from the builder. A cached step keeps its layer. The Go programs build with `-buildvcs=false`,
  so the commit is not in them. A cached `apt-get install` takes no newer packages until its Dockerfile line or the base digest
  changes. Deleting the `buildcache` tags also forces it. Compare two releases with
  `scripts/layer-share.sh ghcr.io/OWNER/moor-box 1.0.0-nightly.N 1.0.0-nightly.M`.
- **Debian, not Alpine.** mise installs glibc builds of Node, Python and Ruby from their official hosts. On musl, Node came
  from a slow unofficial mirror and Ruby compiled from source. The Docker binaries come from the pinned rootless Docker in Docker image.
  The `apt-get` step comes first, so a release build takes it from the layer cache.
- **The agent owns the system directories.** The agent's shell is uid 0 in rootless Docker's user namespace and uid 2000000000
  outside it. `/usr`, `/etc`, `/var`, `/opt`, `/run`, `/home` and `/root` belong to uid 2000000000. So `apt-get install`,
  `mise install` and `uvx` work in the Box. At each start the adapter also gives it `/`, `/tmp`, `/etc/hosts`, `/etc/hostname`
  and `/etc/resolv.conf`, which Docker makes root's. Root shows as nobody in the agent's shell, and a tool that checks who
  owns a path, such as `@swc/core` for its cache, refuses it. Each layer sets ownership as it writes. A separate `chown` layer would copy
  every file and nearly double the image. The `chown` clears setuid bits, so `su` and `passwd` do nothing. The agent needs neither.
- **The phone is a container of the Box's own Docker.** `phone up` runs `ghcr.io/inizio/moor-phone:<VERSION>` there with
  `/dev/kvm`, the display's socket and host networking, so it never leaves the Box. A repository asks for one in its setup
  line, like a database, and its hosts must allow ghcr.io. The volume `moor-phone-avd` in the Box's Docker data holds
  everything the phone remembers, so apps and sign-ins outlive a Box stop. `phone down` saves the running phone and the
  next `phone up` resumes it in seconds. A phone killed with its Box cold boots from its data instead. So does a phone
  whose saved state will not load. `phone up` says which start it was. Its window sets a strut on the right edge, so
  openbox narrows the maximised browser beside it. The emulator's side toolbar docks behind the phone once the work area
  shrinks. The phone's own buttons and `phone adb` remain. Its window is in openbox's above layer. A window that a person drags
  over it, or an agent opens there, stays beneath it, so `phone up` still sees Android where it checks.
  The emulator draws with `-gpu software`, which picks lavapipe for Vulkan and SwiftShader through ANGLE for GLES. With the older
  `swiftshader_indirect`, System UI stopped responding at start in a Box held to 2 CPUs with two busy threads. The phone's
  container runs with `--ipc host`, which is the Box's own IPC namespace, since the phone is a container of the Box's Docker.
  The display's X server lives there, and Mesa paints the window through its shared memory. Without it the window stays grey.
  `phone up` calls the phone ready once the picture at its window's place on the display matches `adb exec-out screencap`.
  Both are scaled to 18x40 grey levels, and the mean difference must be at most 20. It measured 1.4 to 2.7 on six screens
  the phone drew, 73.2 for a grey window without `--ipc host`, and 161.8 for another program's window over it.
  The image writes its VERSION into the saved state. A state saved under another VERSION is not loaded. `phone up` cold
  boots it with its data and says so.
  The image pins the emulator, platform-tools and system image revisions. A build fails when Google serves another
  revision, so bump the pins and VERSION together.
- **PID 1 adopts what the entry starts.** The Box runs with `--init`, but the entry script ends by becoming the Box's
  Docker, which never reaps. So it starts the display, openbox and the redirect setup as `( cmd & )`. The subshell exits at
  once and `docker-init` adopts the command. It reaps the command when it ends, so no dead entry stays in the process table.
- **The Box never runs as root.** The host Docker has no user namespace remap, so root in the Box would be root on the host.
  Rootless Docker in Docker also does not start as root.
- **newuidmap and newgidmap carry file capabilities.** Debian's setuid `newuidmap` cannot write the uid map in the Box, so
  rootless Docker would not start. The image drops their setuid bit and grants `cap_setuid` and `cap_setgid` instead. Both stay owned by root.
- **corepack comes from npm.** Node 25 and later ship no corepack. The image installs it with npm next to the default Node 26.
  A repository that pins Node 24 gets that Node's own corepack.
- **No `--privileged`.** The Box gets `/dev/net/tun`, `/dev/kvm` and seccomp, AppArmor and
  system paths unconfined. Rootless Docker needs no more than that. `--init` reaps the
  processes that sshd and the emulator leave behind.
- **MTU 1280 everywhere.** The task networks and the Box's inner Docker use 1280, so large
  downloads from nested containers do not stall on a smaller path MTU.
- **Two proxies on two networks.** The Box sits on an internal network with the Box egress proxy
  and the relay. The desk proxy sits on another internal network the Box is not on, so its
  address does not connect from the Box.
- **Fixed addresses in the Box network.** Containers inside the Box cannot resolve real names, as the
  relay looks nothing up. So the proxies sit at fixed addresses of a subnet chosen per task.
- **Nested containers need no proxy settings.** The relay answers every name with 198.18.0.1, a benchmark address no
  host uses. In rootless Docker's own network namespace, the Box redirects TCP 443 and 80 to that address to the Box
  egress proxy. A bridged container's connections cross that namespace's nat `PREROUTING`. A container on
  `--network host`, such as an Android emulator, connects from that namespace itself, so its connections cross nat
  `OUTPUT`. The Box adds the same two rules to both chains. Only connections to 198.18.0.1 match, so the inner
  Docker's own pulls, which go through `HTTPS_PROXY`, pass untouched. It takes TLS by its server name and plain HTTP
  by its Host, decrypts it, and judges each request as it judges the shell's. Every nested container trusts its
  certificate (see the next item), so a stack started with `docker compose up` works unchanged. A redirected request
  never gets a credential or the task token, since a container runs code the agent did not write.
  The proxy takes redirected connections from the Box's address only. The rules live in that namespace alone. The
  host's network and the Box container's own are untouched, and the Box needs no new capability.
- **Every nested container and build step trusts the proxy.** The Box's `runc` is `moor-runc`, a wrapper aligned
  with Dagger's `engine/engineutil/cacerts`. Before a container or a build step starts, it adds `/ca/ca.crt` to the
  image's own store. It picks the bundle and anchor directory by distro. It runs the image's `update-ca-certificates`
  or `trust extract` when the image has one. Node, uv, Deno, `curlimages/curl` and Eclipse Temurin read their own roots.
  So does the AWS common runtime, which the AWS CLI uses for S3 transfers.
  So it also sets each variable `BOX_TRUST` names, pointed at the image's own files, and a PKCS12 store in
  `JAVA_TOOL_OPTIONS`. A `docker exec` process gets the
  same variables. Docker hands it the image's environment, not the first process's, so the wrapper adds them on `runc exec`.
  It restores the store's exact bytes after a build step and when a container is deleted. So a built image holds the
  same bundle as one built outside the Box. A
  `commit` or `export` of a running container carries the CA. If the install fails, the container refuses to start and
  docker or podman prints `moor: could not add the proxy CA to <image>: <reason>` (the reason also reaches runc's stderr). This differs from Dagger, which starts without the CA.
  The wrapper also raises the container's `oom_score_adj` to 800, as `ns-shell` does for agent shells, and runc gives
  a `docker exec` process the same score. The Box's own Docker stays at 500, and its death ends the Box. So a Box at
  its memory limit loses a build first.
- **A command that eats the Box's memory dies alone.** Once the Box is ready, the runner splits its memory group in two.
  `sys` holds the Box's Docker, sshd and entry processes. `work` holds every command and nested container, limited to the
  Box's limit less 512 MiB. `ns-shell` and `moor-runc` move each command into `work`, so the kernel chooses among
  commands alone. The entry script mounts the writable view of the group they use. A Box under 1 GiB, on cgroup v1, or
  where the split fails starts as before. Its Box row then says why the guard is off.
  A Box gets half of a shared host's memory. In a VM guest, which is one task's own, it gets all but 1.5 GiB
  (`kube.GuestReserve`), or half of a guest under 3 GiB. The kernel, dockerd and proxies of a
  4 GiB guest held at most 595 MiB while its Box was at the limit. The largest of five live desks peaked at 678 MiB, swap
  included. The guest runs plain runc, because `runc-rl` drops the limits a guest can enforce.
- **A host preset, on by default.** The Box egress proxy also reads a table of public hosts in the domain package. They are
  package registries, system package repositories, container registries, toolchain downloads and certificate authorities.
  Each group is a rule like a plain host list, with no credential, and the proxy decrypts its hosts like any other. A rule in the
  settings for the same host comes first. The `preset_hosts` key turns groups off. Refused requests show on the Run page.
- **One upstream connection per request.** The proxy this replaced never answered a second plain HTTP request on a
  kept-open connection. So the relay opens a new one each time.
- **Decrypt every host.** The proxy reads its task's policy from the portal each second with its own token. It
  intercepts every allowed HTTPS host, so a rule's paths and its credential hold for every client. Only a sibling
  Box is reached undecrypted. Its certificate lands in a volume the Box or desk mounts read-only at `/ca`.
- **One list of certificate and proxy variables.** `domain.BoxTrust` and `domain.BoxProxyEnv` are the lists. The runner
  sets them on the Box, the checkout and the git mirror's container, and names them in `BOX_TRUST` and `BOX_PROXIES`. The
  entry script copies the named ones to the session file that a shell, an `ssh`, the setup line and a Box exec all read.
  `moor-runc` copies the certificate ones to a nested container. `HTTP_PROXY` has the same address as `HTTPS_PROXY`. NuGet sends
  HTTPS to `http_proxy`, and the relay refuses a tunnel. Settings may not set a proxy variable, nor the certificate ones that `reserved` in `rule.go` names. Add a variable to the
  list, and nowhere else. One that replaces a tool's own roots takes `/ca/bundle.pem`. One that adds to them takes `/ca/ca.crt`.

  | Variable | Read by |
  |---|---|
  | `SSL_CERT_FILE` | OpenSSL, so curl, wget, Ruby, PHP and Python; Go, so gh, helm and terraform; uv, cargo, rustup, mise |
  | `CURL_CA_BUNDLE` | a curl built with a fixed path |
  | `GIT_SSL_CAINFO` | a git from mise or conda, which names its own certificates in its config |
  | `REQUESTS_CA_BUNDLE`, `PIP_CERT` | Python's requests, so conda, gcloud and poetry; pip |
  | `AWS_CA_BUNDLE` | the AWS CLI, whose S3 transfers use the AWS common runtime and read no other variable |
  | `NODE_EXTRA_CA_CERTS` | Node, so npm, pnpm, Yarn, corepack and Playwright; Bun |
  | `DENO_TLS_CA_STORE` | Deno |

- **The Box's tools trust the proxy with no settings.** Debian's git links GnuTLS libcurl, which reads only the system store.
  So the Box's entry script adds `/ca/ca.crt` to the system store at start. A JDK installed with `apt-get` builds its own store
  from it. That hook needs root, so the script runs `update-ca-certificates` under `unshare -r`. The file name carries the
  certificate's hash, so a Box from a warm image takes its own proxy's certificate. The Java store keeps earlier ones,
  whose keys ended with their proxies. `NODE_USE_ENV_PROXY=1` sends Node's `fetch` and corepack's downloads through
  `HTTPS_PROXY`, from Node 22.21 on. Node 20's `fetch` has no such setting. Yarn 4 reads no proxy variable of that name, so the shell sets `YARN_HTTPS_PROXY` and
  `YARN_HTTP_PROXY` to the same values.
- **Java build tools get the proxy in their own variables.** Java reads no proxy variable, and a JDK from mise or a tarball
  keeps its own certificates. `GRADLE_OPTS` gives Gradle and its wrapper the store and the proxy. `MAVEN_OPTS` gives Maven the
  store, and `MAVEN_ARGS` a global settings file in `~/.ssh` that holds the proxy. Maven before 3.9 reads no `MAVEN_ARGS`, so it needs
  `-gs ~/.ssh/maven-settings.xml`. Maven 3.9's default transport gets a 407 from the proxy when it downloads
  in parallel, so `MAVEN_OPTS` picks `wagon`. A value from the settings is added after these. The
  shell sets no `JAVA_TOOL_OPTIONS`. Each `java` would print it first, with the proxy's password, and break a script that reads
  the first line of `java -version`. So a plain Java program gets no proxy from the shell.
- **The browser uses the Box egress proxy.** The shell sets `AGENT_BROWSER_PROXY` to `HTTPS_PROXY`. agent-browser answers the proxy's password
  challenge itself, so Chromium's command line carries no password. `AGENT_BROWSER_CA_CERT` points at the proxy's
  certificate, which agent-browser adds to Chromium's own store with `certutil`, as Chromium ignores `SSL_CERT_FILE`.
- **No first-launch requests from the agent CLI.** On a first interactive launch Claude Code registers its official plugin
  marketplace, asking downloads.claude.ai and then github.com, and the desk proxy blocks both. The launcher sets
  `CLAUDE_CODE_DISABLE_OFFICIAL_MARKETPLACE_AUTOINSTALL=1`, which the CLI's own `DISABLE_NONESSENTIAL_TRAFFIC` switch does not cover.
- **No background requests from the browser.** A browser on an allowed page leaves the task no blocked request of its
  own. This holds for agent-browser from the agent's shell or from `docker exec`, and for a plain `chromium` on the
  display. `AGENT_BROWSER_NO_VERSION_CHECK=1`, an image variable as well as a shell one, stops agent-browser's fetch of
  Chrome's release blog. The managed policy turns off network time queries (`BrowserNetworkTimeQueriesEnabled`).
  agent-browser's config file starts its Chromium through `/usr/bin/chromium`, which reads `/etc/chromium.d/moor`.
  That file adds `--disable-background-networking` and `--disable-component-update`. Even with both, the optimization
  guide asks update.googleapis.com for its on-device model's manifest. So `--optimization-guide-manifest-override`
  names a file with no model. Pages lose only the built-in AI APIs.
  The shell's `AGENT_BROWSER_ARGS` turns off Chromium's translate and optimization hint requests. Debian's Chromium 156 posts to accounts.google.com/ListAccounts at start and ignores the
  `SkipListAccountsWithoutGaiaCookies` switch. So `--gaia-url=http://127.0.0.1:9/` moves that lookup to a port
  Chromium refuses to dial, and it fails inside the browser. Chromium's own Google sign-in is off as a result, and
  accounts.google.com still opens as an ordinary page. A managed
  policy file, copied into the image, drops the default search provider, whose New Tab Page loads from google.com.
- **The shell enters the Docker user namespace.** sshd's forced command runs `nsenter -U` into
  rootless Docker's namespace. `id -u` is 0 there, and files land as the Box user outside it.
  A nested container run with the caller's uid can write a bind mount.
- **The desk sends shell commands to the Box.** The desk's `bash` is a wrapper. With `BOX_SSH`
  set, `bash -c` runs the line in the Box over ssh.
- **Stand-in harness.** `harness` starts `standin`, which waits for `/desk/go` and runs
  three commands in the Box. While it waits it answers each line typed to it with
  `standin heard: <line>`, so a terminal test can see its keys reach the harness. With a script
  in `/desk/script` it plays that instead. `publish <page> <verdict>` runs the publish tool.
  `tool <name> [<arguments as JSON>]` calls a tool of the moor MCP server and records its answer in `/desk/play.out`.
  `wait <text>` reads typed lines until one holds the text. The harness exits when the script ends. A later
  image starts a coding agent there instead.
- **Organisation skills.** `fetch-skills` runs at the start of each session, before the launcher. It fetches
  `$MOOR_PORTAL/internal/tasks/$MOOR_TASK/skills` with the task token. It unpacks the answer in `/skills` and makes
  it read-only. It writes `/desk/AGENTS.md`, which is the product contract and, when there are skills, one
  line that names them, tells the agent to invoke a named skill with its skill tool and flags, and falls back to reading the file, which is on the desk, not in the Box. A repository's own skills come in the same archive, and a file named `.repository-skills` lists them. `fetch-skills` reads that file and removes it. The organisation line leaves those skills out. A line of their own names them and tells the agent to read the ones that fit the task first. An answer of 204 means no skills. A 4xx answer places none and says why on the session's screen. Any other
  failure ends the session, with the reason on its screen. The launcher places the skills where its harness looks. `claude` links each into `~/.claude/skills`.
  `standin` links them under `~/.standin/skills` and writes what it placed to `/desk/skills.out`.
- **The contract.** `claude` writes `/desk/AGENTS.md` to `~/.claude/CLAUDE.md` followed by `@/workspace/AGENTS.md` and
  `@/workspace/CLAUDE.md` imports, then one import per file listed in `/workspace/.moor-imports/<repo>`. The runner writes
  that list for each repository it prefetches into `/workspace/<repo>`. So the repositories' files load after the contract,
  and a missing one is skipped. It runs with `--setting-sources user`, so the repository's settings, hooks and MCP servers stay off. `grok`
  copies the contract to `~/.grok/AGENTS.md`, loads the files at `/workspace` itself, and copies each listed file into
  `~/.grok/rules/repo-<repo>-<file>`, as it does the organisation notes. `standin` writes each listed file and its first line to `/desk/imports.out`.
- **The publish tool.** `publish <page.html> --verdict "..."` posts the page to
  `$MOOR_PORTAL/internal/tasks/$MOOR_TASK/results` as the task, with `$MOOR_TASK_TOKEN`. It goes through the desk
  proxy like every desk call. The token is in the desk only, never in the Box or a proxy.
  `publish <folder> --verdict "..." [--entry <page>]` posts the folder's path, which is below /share. The portal reads
  the files from the desk's share, as the MCP `publish` tool does.
  `--name <output>` publishes another output beside the main one, which is the one published first. The main one is what
  the task answers with. Each output has its own versions.
  A Markdown report is `publish report.md --verdict "..."`, or a folder's `--entry report.md`. The portal draws it as the result
  page with a default style. `--summary` is a short text shown with the result of an HTML page. The portal checks a report's
  case tables at publish and adds their counts at the top. `domain.CaseTableRules` states the rules.
- **The refused tool.** The portal's MCP server at `$MOOR_PORTAL/internal/tasks/$MOOR_TASK/mcp` serves the tool
  `refused`. It lists the task's refused requests so far, one per line. It shows at most 100 and counts the rest. Each line holds
  host:port, method and path or CONNECT, reason, count and last time, separated by tabs. The portal holds the whole
  list, including a refusal inside a nested container, which a tool there saw only as a certificate or connection
  error. `claude` gets the server through `--mcp-config`, `grok` through `[mcp_servers.moor]` in its config. Both send
  the placeholder token through the desk proxy, which puts the real one on the route. The server answers the task's own
  token only, with 401 for any other, so a task sees no other task's tools.
