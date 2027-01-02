# portal chart

Runs the portal, which serves pages, the webhook route and runner links. State lives in an existing Postgres. The chart ships no Postgres. It holds no secret value unless you ask it to render the Secret or seed the settings.

The values schema describes every value, and the values file holds the defaults.

## Install

Create the Secret first. The chart only names it.

```sh
kubectl create namespace portal
kubectl -n portal create secret generic portal-secrets \
  --from-literal=database-url='postgres://USER:PASSWORD@HOST:5432/DB?sslmode=require' \
  --from-literal=secret-key="$(openssl rand -base64 32)" \
  --from-literal=internal-secret="$(openssl rand -hex 16)"
helm upgrade --install portal ./deploy/chart -n portal \
  --set image.repository=REGISTRY/portal --set image.digest=sha256:DIGEST \
  --set secrets.existingSecret=portal-secrets \
  --set portal.userHeader=X-Forwarded-Email \
  --set portal.publicURL=https://portal.example.org \
  --wait --timeout 5m
```

Keep the secret key. It encrypts stored secret values, and a new key cannot read them.

To let the chart make the Secret instead, set `secrets.create=true` with `secrets.values.databaseURL`, `secrets.values.secretKey` and `secrets.values.internalSecret`. The Secret is named `<fullname>-secrets` and takes the key names in `secrets.keys`. Set it or `secrets.existingSecret`, not both. A changed value rolls the pods through a checksum annotation.

## Shared database

Set `portal.databaseSchema` to put every table, the migrations and goose's version table in one Postgres schema, made when missing. Other software can then share the database, and its tables stay untouched. It is `PORTAL_DATABASE_SCHEMA`, a plain lower-case identifier. Leave it empty for the schema the database URL selects.

Each replica holds at most 5 database connections and closes one idle for a minute. A rolling update holds twice `replicaCount` pools at once. An old pod keeps its pool through its stop's wait and drain while the next new pod starts. Two replicas then need a role connection limit of 20. With more replicas, set the cap to the limit divided by twice `replicaCount`. Set `PORTAL_DB_MAX_CONNS` in `extraEnv`, or `pool_max_conns` in the database URL, which wins, to change it.

## Task time limit

Set `portal.timeLimit` to how long a task may run before it fails, such as `8h`. It is `PORTAL_TIME_LIMIT`. Leave it empty for the portal default, 4h.

## Team home

Set `portal.homeRepo` to `github.com/owner/name`, or add `@branch`. Each replica then fetches the team home with the GitHub App in Settings. It fetches at start, on each push to that branch, and every 5 minutes (`PORTAL_HOME_REFRESH` in `extraEnv`). A push reaches one replica, so each task start and each prepare also asks GitHub for the newest commit. The copy stays in memory, so the pod needs no volume, sidecar or cron. The App needs read access to the repository and a push webhook.

`portal.homeDir` is the other way. A folder mounted through `extraVolumes` is kept current by something else. The two are exclusive.

## Seed settings

Set `seed.settings` to a whole settings document, with real secret values inline, and the portal comes up configured. At start, when no settings version exists, it saves the document as version 1 by "seed". The checks and the sealing are those of a person's save. When one exists it does nothing and does not read the file. A document the editor would refuse stops the pod with the problems, never a secret value. Replicas that start together make one version 1. The chart keeps the document in a Secret named `<fullname>-seed`, mounted read-only, and a change to it rolls the pods.

## Migrations

Each pod migrates on start. The store takes a Postgres advisory lock through goose. Pods that start together apply each migration once and the rest find nothing to do. The cluster test starts both replicas from an empty database three times and checks the migration table each time.

The spec describes a migration Job before the rollout. The portal has no migrate-only command, so the chart has no Job. Schema changes only add, so a pod of the previous version keeps working while a new pod migrates.

## Stop rule

A pod told to stop sleeps for stop.waitSeconds (10) while the Service stops sending traffic. The portal then drains for at most stop.drainSeconds (30). The termination grace period (60) must be longer than both, and the chart refuses to render otherwise. Rollouts run one pod at a time with a disruption budget, and pods spread across nodes when the cluster has them.

The sleep is the kubelet's own preStop sleep, so the chart needs Kubernetes 1.30 or newer.

## Sign-in

The portal trusts the header named by portal.userHeader and checks nothing else. An OIDC proxy in front sets it, and the chart writes none. Use oauth2-proxy and its official chart.

```sh
helm repo add oauth2-proxy https://oauth2-proxy.github.io/manifests
kubectl -n portal create secret generic oauth2-proxy \
  --from-literal=client-id=CLIENT_ID --from-literal=client-secret=CLIENT_SECRET \
  --from-literal=cookie-secret="$(openssl rand -base64 24 | tr -- '+/' '-_')"
helm upgrade --install oauth2-proxy oauth2-proxy/oauth2-proxy -n portal \
  -f deploy/chart/examples/oauth2-proxy-values.yaml
```

The example values set the issuer, the allowed email domain, the upstream (this chart's Service) and the proxy's own Ingress. In reverse-proxy mode the proxy sets X-Forwarded-Email, which is the value to give portal.userHeader.

People reach the portal only through the proxy's host. A request that reaches the Service directly can name any person, so nothing else may route to it.

### Without a proxy

With portal.signIn oidc the portal signs people in itself, and no proxy stands in front. Set portal.oidc.issuer and portal.oidc.clientID, and set portal.publicURL. Register portal.publicURL followed by /oauth2/callback as the client's redirect URI, the path oauth2-proxy used, so a client registered for the proxy needs no change. A public client uses PKCE alone. A confidential client's secret goes in the Secret's oidc-client-secret key, which the portal reads when it is there. The person is the email the provider vouches for. The portal reads it from the ID token, or from the userinfo endpoint when the ID token has none. It is the same value X-Forwarded-Email held, so the people the proxy named keep their tasks.

A browser that is not signed in goes straight to the provider, and an API request gets 401. A session lasts 7 days. Sign-out drops it and goes to the provider's end_session_endpoint when the provider offers one. Automation signs in with a service token from Settings as a bearer header, `Authorization: Bearer moor_svc_...`, on pages and the API alike. There is no password sign-in.

## Machine paths

Some callers cannot sit behind a browser sign-in. They are the GitHub webhook, the runner join and link, and the proxies and desks of tasks with their per-task tokens. A browser reading a published result's files is one too. A result page runs sandboxed with no origin. So the browser sends no session cookie with the pictures it loads, and the signature in each file's address is the only key. The page itself stays behind the sign-in. Turn on the chart's own Ingress with a host of its own. It routes only these paths and never the portal's own pages. They are `/hooks/github`, `/runner/join`, `/runner/link`, `/internal/policy`, `/internal/credentials`, `/internal/blocked`, `/internal/tasks` and `/files`. The desk publishes its result at `/internal/tasks/<id>/results`. A result's files are at `/files/<id>/<version>/<path>?exp=<unix time>&sig=<signature>`, each signed for that one file. Every one is a plain prefix, so no controller needs a regular expression and none is set. `ingress.patterns` stays for a route of your own, and the chart then sets the ingress-nginx `use-regex` annotation. Another controller needs its own way to read a pattern. The terminal hop between replicas, under `/internal/terminal`, stays inside the cluster. Event streams are long responses, so turn response buffering off in the controller.

`ingress.hosts` makes one Ingress per entry, named `<fullname>-<name>`, when the machine paths need more than one host or class. An entry takes `host`, `className`, `tlsSecretName`, `paths`, `patterns` and `annotations`. A field it sets, an empty list too, replaces the top-level one.

## Join command

Add host shows one line that joins a host and starts its runner. Set `portal.runnerArgs` to the flags it ends with. Its four image flags, `-box-image REPO/moor-box:VERSION -desk-image REPO/moor-desk:VERSION -relay-image REPO/moor-relay:VERSION -proxy-image REPO/moor-proxy:VERSION`, name the task images. The portal names these images on each task start and leaves them off the join line. So a new version here reaches every host with no edit on it. Once it has pulled them, a runner removes other tags of the same four repositories that no container uses. Old releases then do not fill the disk. The runner flag `-keep-old-images` turns that off.
Set `portal.runnerReleaseURL` to where runner releases live, such as `https://github.com/OWNER/moor/releases/download`. Each runner of another build then updates itself to the portal's build and restarts, and its tasks keep running. A release whose runner is the same as the host's sends no update, so the host keeps showing its older build. The Machines row says why a runner was not updated.
CD publishes them as `ghcr.io/OWNER/moor-{box,desk,relay,proxy}` with the same version tag as the portal image. Set `PORTAL_KEEP_WINDOW` through `extraEnv` to change how long a finished task keeps its containers. The default is 24 hours. Set `PORTAL_KEEP_ENDED` to change how many finished tasks each host keeps at once. Past it, the ones that finished first are released. The default is 20. Set `PORTAL_CPU_FLOOR` to change how many processors a host's host must have free to take a new task. The default is 2, and 0 holds no task for processors. Set `PORTAL_SWAP_FLOOR` to change how many GiB of swap a host keeps free while Boxes sleep on it. Under it, the Box that slept longest is stopped. The default is 6, and 0 stops no sleeping Box for swap. Set `PORTAL_PREPARE_TASKS` to `true` to prepare a repository by a task whose agent sees setup run, in place of the build with no agent. It is off by default. Turn it on only once every runner can save a state from a running Box.

## Runner in the cluster

`runner.enabled` (off by default) adds a runner that hosts task Boxes in this cluster. It makes a ServiceAccount `moor-runner`, a PVC `moor-runner-state` and a one-replica Deployment `moor-runner`. The Deployment restarts by Recreate. It needs a runner with the kube provider, because the flags `-provider`, `-namespace` and `-uid` are not in the runner yet. Set `runner.image.repository` and `runner.image.tag`. The render fails without them. The flags are `-provider kube -namespace <runner.boxNamespace> -uid 1000 -slots <runner.slots> -portal <link URL>`, then `runner.extraArgs`. Set `runner.podShape` to `vm` and `runner.vmhostImage` to the vmhost image to run each task's Docker in a cloud-hypervisor guest. The flags are then `-pod-shape vm -vmhost-image <runner.vmhostImage> -guest-memory <runner.guestMemory> -pod-storage-max <runner.podStorageMax> -disk-step <runner.diskStep> -disk-grow-below <runner.diskGrowBelow>` in place of `-uid 1000 -boxhost-image`, and the render fails without the image. `runner.guestMemory` (16Gi) is the guest's RAM. The runner computes the pod's memory request and limit from it (`kube.VMLimit`). The host cgroup then cannot OOM-kill the pod. A task pod's volume claim starts at the runner's `-pod-storage` (20Gi, set through `runner.extraArgs`). The runner grows it while the Box runs, when the guest has less than `runner.diskGrowBelow` (5Gi) free. Each grow adds `runner.diskStep` (20Gi), up to `runner.podStorageMax` (60Gi). A `-pod-storage` equal to `runner.podStorageMax` turns growing off. The StorageClass must have `allowVolumeExpansion: true`. A claim never shrinks. With `vm`, the vmhost trims the guest and then the claim 5 minutes after a start, and then every hour. A storage class that supports discard, such as Longhorn, then gets the freed space back. The task pod needs `/dev/kvm` from the `devic.es/kvm` device plugin and `/dev/net/tun` on the node. The runner keeps its key and its state under `runner.state.mountPath`, which is the PVC.

Set `runner.portal` to the portal's address, such as `https://portal.example.org`. The render fails without it. On its first start the Deployment's `join` init container runs `moor-runner join -enrol-only -portal <runner.portal>` and prints an address to open. Open it, signed in to the portal, and approve the host. The init container then writes the host's key to `<runner.state.mountPath>/moor-runner/<host id>/runner.key` on the PVC and ends, and the runner finds its id and key there. Later starts find the key and skip the join. The host is named `runner.name` in the portal, or the release name when it is empty.

```sh
kubectl -n <namespace> logs deploy/moor-runner -c join -f
```

A host that already has a runner id and a one-time join token can join with them instead. Set `runner.id` to the id, put the token in a Secret under the key `token` and name it in `runner.joinSecret`. The render fails with an id and no Secret. The key is then `<runner.state.mountPath>/runner.key`, and the runner gets `-key` and `-id <runner.id>`.

```sh
kubectl create secret generic moor-runner-join --from-literal=token=<join token>
```

The chart does not make the Role or the RoleBinding. Apply them by hand, with the release's namespace in place of `<release namespace>`:

```sh
kubectl create namespace moor-boxes
kubectl label namespace moor-boxes pod-security.kubernetes.io/enforce=privileged
kubectl -n moor-boxes create role moor-runner --verb=get,list,watch,create,update,patch,delete --resource=pods,persistentvolumeclaims
kubectl -n moor-boxes create role moor-runner-exec --verb=create,get --resource=pods/exec,pods/portforward
kubectl -n moor-boxes create rolebinding moor-runner --role=moor-runner --serviceaccount=<release namespace>:moor-runner
kubectl -n moor-boxes create rolebinding moor-runner-exec --role=moor-runner-exec --serviceaccount=<release namespace>:moor-runner
```
