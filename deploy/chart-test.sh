#!/bin/sh
# Renders the chart and checks the rules the spec sets for a deploy without disruption. Offline: needs helm and yq.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
chart="$here/chart"
fails=0

render() { helm template portal "$chart" -f "$chart/ci/values.yaml" "$@"; }
pick() { "${YQ:-yq}" eval-all -N "$1" -; }
vals() { # vals <helm args>... : render with the values file on stdin
	f=$(mktemp)
	cat >"$f"
	render -f "$f" "$@"
	rm -f "$f"
}

check() { # check <name> <got> <want>
	if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: got '$2', want '$3'" >&2; fails=$((fails + 1)); fi
}
refuses() { # refuses <name> <helm args>... : the render must fail
	name=$1
	shift
	if render "$@" >/dev/null 2>&1; then echo "FAIL $name: rendered, want a refusal" >&2; fails=$((fails + 1)); else echo "ok   $name"; fi
}

out=$(render)
dep() { printf '%s\n' "$out" | pick "select(.kind == \"Deployment\") | $1"; }
kinds=$(printf '%s\n' "$out" | pick '.kind' | sort | tr '\n' ' ')

check "kinds rendered by default" "$kinds" "Deployment PodDisruptionBudget Service ServiceAccount "
check "two replicas" "$(dep .spec.replicas)" 2
check "roll one at a time" "$(dep '.spec.strategy.rollingUpdate | .maxSurge + "/" + .maxUnavailable')" "1/0"
check "readiness on /readyz" "$(dep '.spec.template.spec.containers[0].readinessProbe.httpGet.path')" /readyz
check "liveness on /healthz" "$(dep '.spec.template.spec.containers[0].livenessProbe.httpGet.path')" /healthz
check "waits for traffic to move" "$(dep '.spec.template.spec.containers[0].lifecycle.preStop.sleep.seconds')" 10
check "grace period beats wait plus drain" "$(dep '.spec.template.spec.terminationGracePeriodSeconds > 40')" true
check "pods spread across nodes" "$(dep '.spec.template.spec.topologySpreadConstraints[0].topologyKey')" kubernetes.io/hostname
check "runs as non-root" "$(dep '.spec.template.spec.securityContext.runAsNonRoot')" true
check "root filesystem read-only" "$(dep '.spec.template.spec.containers[0].securityContext.readOnlyRootFilesystem')" true
check "no service account token" "$(dep '.spec.template.spec.automountServiceAccountToken')" false
check "listens on every address" "$(dep '.spec.template.spec.containers[0].env[] | select(.name == "PORTAL_LISTEN") | .value')" 0.0.0.0:8080
check "replica reachable by pod address" "$(dep '.spec.template.spec.containers[0].env[] | select(.name == "PORTAL_INTERNAL_URL") | .value')" 'http://$(POD_IP):8080'
check "database url from a secret" "$(dep '.spec.template.spec.containers[0].env[] | select(.name == "PORTAL_DATABASE_URL") | .valueFrom.secretKeyRef.name')" portal-secrets
check "secret key from a secret" "$(dep '.spec.template.spec.containers[0].env[] | select(.name == "PORTAL_SECRET_KEY") | .valueFrom.secretKeyRef.key')" secret-key
check "internal secret from a secret" "$(dep '.spec.template.spec.containers[0].env[] | select(.name == "PORTAL_INTERNAL_SECRET") | .valueFrom.secretKeyRef.key')" internal-secret
check "chart holds no secret value" "$(printf '%s\n' "$out" | pick 'select(.kind == "Secret") | .kind')" ""
check "disruption budget allows one" "$(printf '%s\n' "$out" | pick 'select(.kind == "PodDisruptionBudget") | .spec.maxUnavailable')" 1
check "no GitHub settings by default" "$(dep '[.spec.template.spec.containers[0].env[] | select(.name | test("GITHUB"))] | length')" 0

check "no home repository by default" "$(dep '[.spec.template.spec.containers[0].env[] | select(.name == "PORTAL_HOME_REPO")] | length')" 0
hr=$(render --set 'portal.homeRepo=github.com/example-org/team-home@main')
check "home repository reaches the portal" "$(printf '%s\n' "$hr" | pick 'select(.kind == "Deployment") | .spec.template.spec.containers[0].env[] | select(.name == "PORTAL_HOME_REPO") | .value')" "github.com/example-org/team-home@main"
refuses "refuses a home repository with a home folder" --set portal.homeRepo=github.com/example-org/team-home --set portal.homeDir=/home-repo
refuses "refuses a missing Secret name" --set secrets.existingSecret=
refuses "refuses a missing user header" --set portal.userHeader=
refuses "refuses a grace period that cuts the drain" --set stop.waitSeconds=10 --set stop.drainSeconds=30 --set terminationGracePeriodSeconds=40
check "no runner args by default" "$(dep '[.spec.template.spec.containers[0].env[] | select(.name == "PORTAL_RUNNER_ARGS")] | length')" 0
ra=$(render --set 'portal.runnerArgs=-box-image b:1 -desk-image d:1')
check "runner args reach the portal" "$(printf '%s\n' "$ra" | pick 'select(.kind == "Deployment") | .spec.template.spec.containers[0].env[] | select(.name == "PORTAL_RUNNER_ARGS") | .value')" "-box-image b:1 -desk-image d:1"
check "no runner release URL by default" "$(dep '[.spec.template.spec.containers[0].env[] | select(.name == "PORTAL_RUNNER_RELEASE_URL")] | length')" 0
rr=$(render --set portal.runnerReleaseURL=https://github.com/example-org/moor/releases/download)
check "runner release URL reaches the portal" "$(printf '%s\n' "$rr" | pick 'select(.kind == "Deployment") | .spec.template.spec.containers[0].env[] | select(.name == "PORTAL_RUNNER_RELEASE_URL") | .value')" https://github.com/example-org/moor/releases/download
check "no time limit by default" "$(dep '[.spec.template.spec.containers[0].env[] | select(.name == "PORTAL_TIME_LIMIT")] | length')" 0
tl=$(render --set portal.timeLimit=8h)
check "time limit reaches the portal" "$(printf '%s\n' "$tl" | pick 'select(.kind == "Deployment") | .spec.template.spec.containers[0].env[] | select(.name == "PORTAL_TIME_LIMIT") | .value')" 8h

ing=$(render --set ingress.enabled=true --set ingress.host=portal.example.org)
check "ingress on request" "$(printf '%s\n' "$ing" | pick 'select(.kind == "Ingress") | .spec.rules[0].host')" portal.example.org
check "ingress exposes only the machine paths" "$(printf '%s\n' "$ing" | pick 'select(.kind == "Ingress") | [.spec.rules[0].http.paths[].path] | join(" ")')" "/hooks/github /runner/join /runner/link /internal/policy /internal/credentials /internal/blocked /internal/tasks /files"
check "every default path is a plain prefix" "$(printf '%s\n' "$ing" | pick 'select(.kind == "Ingress") | [.spec.rules[0].http.paths[] | select(.pathType != "Prefix") | .path] | length')" 0
rx=$(render --set ingress.enabled=true --set ingress.host=portal.example.org --set 'ingress.patterns={/x/[^/]+/y}')
check "a pattern is a pattern path" "$(printf '%s\n' "$rx" | pick 'select(.kind == "Ingress") | [.spec.rules[0].http.paths[] | select(.pathType == "ImplementationSpecific") | .path] | join(" ")')" "/x/[^/]+/y"
check "patterns are read as regular expressions" "$(printf '%s\n' "$rx" | pick 'select(.kind == "Ingress") | .metadata.annotations["nginx.ingress.kubernetes.io/use-regex"]')" true
check "ingress leaves out what a person uses" "$(printf '%s\n' "$ing" | pick 'select(.kind == "Ingress") | [.spec.rules[0].http.paths[].path | select(. == "/" or . == "/api" or . == "/api/tasks" or test("^/internal/terminal") or . == "/internal")] | length')" 0
noregex=$(render --set ingress.enabled=true --set ingress.host=portal.example.org --set 'ingress.patterns=null')
check "no pattern, no regex annotation" "$(printf '%s\n' "$noregex" | pick 'select(.kind == "Ingress") | .metadata.annotations["nginx.ingress.kubernetes.io/use-regex"] // "none"')" none

# Everything the new options add is absent until it is asked for.
check "no schema by default" "$(dep '[.spec.template.spec.containers[0].env[] | select(.name == "PORTAL_DATABASE_SCHEMA")] | length')" 0
check "no seed by default" "$(dep '[.spec.template.spec.containers[0].env[] | select(.name == "PORTAL_SEED_SETTINGS_FILE")] | length')" 0
check "no volumes by default" "$(dep '.spec.template.spec.volumes // "none"')" none
check "no mounts by default" "$(dep '.spec.template.spec.containers[0].volumeMounts // "none"')" none
check "no rollout annotation by default" "$(dep '.spec.template.metadata.annotations // "none"')" none
sc=$(render --set portal.databaseSchema=moor)
check "schema reaches the portal" "$(printf '%s\n' "$sc" | pick 'select(.kind == "Deployment") | .spec.template.spec.containers[0].env[] | select(.name == "PORTAL_DATABASE_SCHEMA") | .value')" moor

seeded() { vals "$@" <<'EOF'
seed:
  settings: |
    # first settings
    protected_branches: [main]
    credentials: {shop: {value: "p@ss: word #1"}}
EOF
}
sd=$(seeded)
sdep() { printf '%s\n' "$sd" | pick "select(.kind == \"Deployment\") | $1"; }
check "seed renders a Secret of its own" "$(printf '%s\n' "$sd" | pick 'select(.kind == "Secret") | .metadata.name')" portal-seed
check "seed document is kept as typed" "$(printf '%s\n' "$sd" | pick 'select(.kind == "Secret") | .stringData["settings.yaml"]' | sed '$d')" '# first settings
protected_branches: [main]
credentials: {shop: {value: "p@ss: word #1"}}'
check "seed file named to the portal" "$(sdep '.spec.template.spec.containers[0].env[] | select(.name == "PORTAL_SEED_SETTINGS_FILE") | .value')" /etc/portal/seed/settings.yaml
check "seed mounted from its Secret" "$(sdep '.spec.template.spec.volumes[] | select(.name == "seed") | .secret.secretName')" portal-seed
check "seed mounted read-only where the portal reads it" "$(sdep '.spec.template.spec.containers[0].volumeMounts[] | select(.name == "seed") | .readOnly | tostring + " "' )$(sdep '.spec.template.spec.containers[0].volumeMounts[] | select(.name == "seed") | .mountPath')" "true /etc/portal/seed"
check "seed leaves the database secret to the existing one" "$(printf '%s\n' "$sd" | pick 'select(.kind == "Secret") | .metadata.name' | wc -l | tr -d ' ')" 1
check "seed is not a ConfigMap" "$(printf '%s\n' "$sd" | pick 'select(.kind == "ConfigMap") | .kind')" ""
both=$(vals --set 'extraVolumes[0].name=home' --set 'extraVolumeMounts[0].name=home' --set 'extraVolumeMounts[0].mountPath=/home-repo' <<'EOF'
seed:
  settings: "protected_branches: []"
EOF
)
check "seed and extra volumes coexist" "$(printf '%s\n' "$both" | pick 'select(.kind == "Deployment") | [.spec.template.spec.volumes[].name] | join(" ")')" "seed home"
check "seed and extra mounts coexist" "$(printf '%s\n' "$both" | pick 'select(.kind == "Deployment") | [.spec.template.spec.containers[0].volumeMounts[].name] | join(" ")')" "seed home"
sum() { printf '%s\n' "$1" | pick 'select(.kind == "Deployment") | .spec.template.metadata.annotations["checksum/secrets"]'; }
other=$(vals <<'EOF'
seed:
  settings: "protected_branches: []"
EOF
)
check "same seed, same rollout checksum" "$(sum "$other")" "$(sum "$(vals <<'EOF'
seed:
  settings: "protected_branches: []"
EOF
)")"
check "another seed rolls the pods" "$([ "$(sum "$other")" != "$(sum "$sd")" ] && echo changed)" changed

secrets() { vals "$@" <<'EOF'
secrets:
  existingSecret: ""
  create: true
  values:
    databaseURL: postgres://u:p@db.example.org:5432/app
    secretKey: a2V5
    internalSecret: shared
EOF
}
cs=$(secrets)
check "chart renders the Secret on request" "$(printf '%s\n' "$cs" | pick 'select(.kind == "Secret") | .metadata.name')" portal-secrets
check "rendered Secret holds the three values" "$(printf '%s\n' "$cs" | pick 'select(.kind == "Secret") | [.stringData["database-url"], .stringData["secret-key"], .stringData["internal-secret"]] | join(" ")')" "postgres://u:p@db.example.org:5432/app a2V5 shared"
check "pod reads the rendered Secret" "$(printf '%s\n' "$cs" | pick 'select(.kind == "Deployment") | [.spec.template.spec.containers[0].env[] | select(.valueFrom.secretKeyRef) | .valueFrom.secretKeyRef.name] | unique | join(" ")')" portal-secrets
check "rendered Secret follows the key names" "$(secrets --set secrets.keys.databaseURL=url | pick 'select(.kind == "Secret") | .stringData.url')" postgres://u:p@db.example.org:5432/app
check "another secret value rolls the pods" "$([ "$(sum "$cs")" != "$(sum "$(secrets --set secrets.values.internalSecret=other)")" ] && echo changed)" changed
check "an existing Secret adds no rollout annotation" "$(sum "$out")" null
refuses "refuses both a created and an existing Secret" --set secrets.create=true --set secrets.values.databaseURL=x --set secrets.values.secretKey=y --set secrets.values.internalSecret=z
refuses "refuses a created Secret without its database URL" --set secrets.existingSecret= --set secrets.create=true --set secrets.values.secretKey=y --set secrets.values.internalSecret=z
refuses "refuses a created Secret without its secret key" --set secrets.existingSecret= --set secrets.create=true --set secrets.values.databaseURL=x --set secrets.values.internalSecret=z
refuses "refuses a created Secret without its internal secret" --set secrets.existingSecret= --set secrets.create=true --set secrets.values.databaseURL=x --set secrets.values.secretKey=y
pa=$(secrets --set podAnnotations.team=ops)
check "pod annotations stay beside the checksum" "$(printf '%s\n' "$pa" | pick 'select(.kind == "Deployment") | .spec.template.metadata.annotations | keys | join(" ")')" "checksum/secrets team"

hosts() { vals --set ingress.enabled=true "$@" <<'EOF'
ingress:
  host: portal.example.org
  className: nginx
  tlsSecretName: portal-tls
  hosts:
    - name: runners
      host: runners.example.org
      patterns: ['/x/[^/]+/y']
    - name: hooks
      host: hooks.example.org
      className: internal
      tlsSecretName: ""
      paths: [/hooks/github]
      patterns: []
      annotations: {example.org/zone: edge}
EOF
}
hs=$(hosts)
ing() { printf '%s\n' "$hs" | pick "select(.kind == \"Ingress\" and .metadata.name == \"$1\") | $2"; }
check "one Ingress per host entry" "$(printf '%s\n' "$hs" | pick 'select(.kind == "Ingress") | .metadata.name' | sort | tr '\n' ' ')" "portal-hooks portal-runners "
check "an entry keeps the top-level class" "$(ing portal-runners .spec.ingressClassName)" nginx
check "an entry may replace the class" "$(ing portal-hooks .spec.ingressClassName)" internal
check "an entry keeps the top-level TLS Secret" "$(ing portal-runners '.spec.tls[0].secretName + " " + .spec.tls[0].hosts[0]')" "portal-tls runners.example.org"
check "an entry may drop the TLS Secret" "$(ing portal-hooks '.spec.tls // "none"')" none
check "an entry keeps the default paths" "$(ing portal-runners '[.spec.rules[0].http.paths[] | select(.pathType == "Prefix") | .path] | join(" ")')" "/hooks/github /runner/join /runner/link /internal/policy /internal/credentials /internal/blocked /internal/tasks /files"
check "an entry may replace the paths and empty the patterns" "$(ing portal-hooks '[.spec.rules[0].http.paths[].path] | join(" ")')" "/hooks/github"
check "an empty pattern list leaves the regex annotation out" "$(ing portal-hooks '.metadata.annotations["nginx.ingress.kubernetes.io/use-regex"] // "none"')" none
check "an entry with patterns gets the regex annotation" "$(ing portal-runners '.metadata.annotations["nginx.ingress.kubernetes.io/use-regex"]')" true
check "an entry sets its own annotations" "$(ing portal-hooks '.metadata.annotations["example.org/zone"]')" edge
check "an entry's host is its own" "$(ing portal-hooks .spec.rules[0].host)" hooks.example.org
check "every Ingress backs onto the portal Service" "$(printf '%s\n' "$hs" | pick 'select(.kind == "Ingress") | .spec.rules[0].http.paths[0].backend.service.name' | sort -u)" portal
nameless=$(printf 'ingress:\n  hosts:\n    - host: a.example.org\n')
refuses "refuses a host entry without a name" --set ingress.enabled=true -f /dev/stdin <<EOF
$nameless
EOF
refuses "refuses a host entry without a host" --set ingress.enabled=true --set ingress.host= --set 'ingress.hosts[0].name=a'
inherit=$(render --set ingress.enabled=true --set ingress.host=portal.example.org --set 'ingress.hosts[0].name=a')
check "an entry without a host takes the top-level one" "$(printf '%s\n' "$inherit" | pick 'select(.kind == "Ingress") | .metadata.name + " " + .spec.rules[0].host')" "portal-a portal.example.org"

check "header sign-in by default" "$(dep '[.spec.template.spec.containers[0].env[] | select(.name == "PORTAL_SIGN_IN")] | length')" 0
own=$(render --set portal.signIn=github --set portal.userHeader=)
odep() { printf '%s\n' "$own" | pick "select(.kind == \"Deployment\") | $1"; }
check "own sign-in reaches the portal" "$(odep '.spec.template.spec.containers[0].env[] | select(.name == "PORTAL_SIGN_IN") | .value')" github
check "own sign-in sets no user header" "$(odep '[.spec.template.spec.containers[0].env[] | select(.name == "PORTAL_USER_HEADER")] | length')" 0
check "client id from the Secret" "$(odep '.spec.template.spec.containers[0].env[] | select(.name == "PORTAL_GITHUB_CLIENT_ID") | .valueFrom.secretKeyRef.name + " " + .valueFrom.secretKeyRef.key')" "portal-secrets github-client-id"
check "client secret from the Secret" "$(odep '.spec.template.spec.containers[0].env[] | select(.name == "PORTAL_GITHUB_CLIENT_SECRET") | .valueFrom.secretKeyRef.name + " " + .valueFrom.secretKeyRef.key')" "portal-secrets github-client-secret"
refuses "refuses an unknown sign-in" --set portal.signIn=proxy
check "the owner's person key reaches the portal" "$(render --set portal.signIn=github --set portal.userHeader= --set portal.ownerPerson=github.com/1001 | pick 'select(.kind == "Deployment") | .spec.template.spec.containers[0].env[] | select(.name == "PORTAL_OWNER_PERSON") | .value')" github.com/1001
refuses "refuses an owner that is no person key" --set portal.signIn=github --set portal.userHeader= --set portal.ownerPerson=mia@example.com
ownsecret() { secrets --set portal.signIn=github --set portal.userHeader= "$@"; }
check "rendered Secret holds the app's client id and secret" "$(ownsecret --set secrets.values.githubClientID=Iv1.example --set secrets.values.githubClientSecret=s3 | pick 'select(.kind == "Secret") | .stringData["github-client-id"] + " " + .stringData["github-client-secret"]')" "Iv1.example s3"
check "refuses a created Secret without the client secret" "$(ownsecret --set secrets.values.githubClientID=Iv1.example 2>/dev/null | pick 'select(.kind == "Secret") | .kind')" ""
penv() { printf '%s\n' "$1" | pick "select(.kind == \"Deployment\") | .spec.template.spec.containers[0].env[] | select(.name == \"$2\") | $3"; }
oidc=$(render --set portal.signIn=oidc --set portal.userHeader= --set portal.oidc.issuer=https://id.example.org --set portal.oidc.clientID=portal --set portal.publicURL=https://portal.example.org)
check "oidc sign-in reaches the portal" "$(penv "$oidc" PORTAL_SIGN_IN .value) $(penv "$oidc" PORTAL_OIDC_ISSUER .value) $(penv "$oidc" PORTAL_OIDC_CLIENT_ID .value)" "oidc https://id.example.org portal"
check "oidc sign-in sets no user header" "$(printf '%s
' "$oidc" | pick 'select(.kind == "Deployment") | [.spec.template.spec.containers[0].env[] | select(.name == "PORTAL_USER_HEADER")] | length')" 0
check "oidc client secret is an optional Secret key" "$(penv "$oidc" PORTAL_OIDC_CLIENT_SECRET '.valueFrom.secretKeyRef | .name + " " + .key + " " + (.optional | tostring)')" "portal-secrets oidc-client-secret true"
refuses "refuses oidc sign-in without a public URL" --set portal.signIn=oidc --set portal.oidc.issuer=https://id.example.org --set portal.oidc.clientID=portal
refuses "refuses oidc sign-in without an issuer" --set portal.signIn=oidc --set portal.oidc.clientID=portal --set portal.publicURL=https://portal.example.org
oidcsecret() { secrets --set portal.signIn=oidc --set portal.oidc.issuer=https://id.example.org --set portal.oidc.clientID=portal --set portal.publicURL=https://portal.example.org "$@"; }
check "rendered Secret holds the oidc client secret when given" "$(oidcsecret --set secrets.values.oidcClientSecret=s3 | pick 'select(.kind == "Secret") | .stringData["oidc-client-secret"]')" s3
check "rendered Secret has no oidc client secret for a public client" "$(oidcsecret | pick 'select(.kind == "Secret") | .stringData | keys | length')" 3
check "header sign-in keeps the Secret's three values" "$(printf '%s\n' "$cs" | pick 'select(.kind == "Secret") | .stringData | keys | length')" 3

np=$(render --set service.type=NodePort --set service.nodePort=30080)
check "node port when set" "$(printf '%s\n' "$np" | pick 'select(.kind == "Service") | .spec.ports[0].nodePort')" 30080

one=$(render --set replicaCount=1)
check "one replica still renders" "$(printf '%s\n' "$one" | pick 'select(.kind == "Deployment") | .spec.replicas')" 1

check "no blob store by default" "$(dep '[.spec.template.spec.containers[0].env[] | select(.name | test("^PORTAL_BLOBS_"))] | length')" 0
check "no blob keys in a rendered Secret by default" "$(printf '%s\n' "$cs" | pick 'select(.kind == "Secret") | .stringData | keys | length')" 3
blobvals() { vals "$@" <<'EOF'
blobs:
  s3:
    endpoint: http://rustfs:9000
    bucket: moor
    region: us-east-1
    prefix: results
EOF
}
bs=$(blobvals)
check "blob endpoint reaches the portal" "$(penv "$bs" PORTAL_BLOBS_ENDPOINT .value)" http://rustfs:9000
check "blob bucket reaches the portal" "$(penv "$bs" PORTAL_BLOBS_BUCKET .value)" moor
check "blob region reaches the portal" "$(penv "$bs" PORTAL_BLOBS_REGION .value)" us-east-1
check "blob prefix reaches the portal" "$(penv "$bs" PORTAL_BLOBS_PREFIX .value)" results
check "blob access key from the Secret" "$(penv "$bs" PORTAL_BLOBS_ACCESS_KEY '.valueFrom.secretKeyRef.name + " " + .valueFrom.secretKeyRef.key')" "portal-secrets blobs-access-key"
check "blob secret key from the Secret" "$(penv "$bs" PORTAL_BLOBS_SECRET_KEY '.valueFrom.secretKeyRef.name + " " + .valueFrom.secretKeyRef.key')" "portal-secrets blobs-secret-key"
check "blob region and prefix stay out when unset" "$(blobvals --set blobs.s3.region= --set blobs.s3.prefix= | pick 'select(.kind == "Deployment") | [.spec.template.spec.containers[0].env[] | select(.name == "PORTAL_BLOBS_REGION" or .name == "PORTAL_BLOBS_PREFIX")] | length')" 0
check "blob keys follow the key names" "$(penv "$(blobvals --set secrets.keys.blobsAccessKey=ak)" PORTAL_BLOBS_ACCESS_KEY .valueFrom.secretKeyRef.key)" ak
bsec() { secrets --set blobs.s3.endpoint=http://rustfs:9000 --set blobs.s3.bucket=moor "$@"; }
bc=$(bsec --set blobs.s3.accessKey=AK --set blobs.s3.secretKey=SK)
check "rendered Secret holds the blob keys" "$(printf '%s\n' "$bc" | pick 'select(.kind == "Secret") | .stringData["blobs-access-key"] + " " + .stringData["blobs-secret-key"]')" "AK SK"
check "another blob key rolls the pods" "$([ "$(sum "$bc")" != "$(sum "$(bsec --set blobs.s3.accessKey=AK --set blobs.s3.secretKey=other)")" ] && echo changed)" changed
refuses "refuses a blob endpoint without a bucket" --set blobs.s3.endpoint=http://rustfs:9000
refuses "refuses a blob bucket without an endpoint" --set blobs.s3.bucket=moor
refuses "refuses a created Secret without the blob access key" --set secrets.existingSecret= --set secrets.create=true --set secrets.values.databaseURL=x --set secrets.values.secretKey=y --set secrets.values.internalSecret=z --set blobs.s3.endpoint=http://rustfs:9000 --set blobs.s3.bucket=moor --set blobs.s3.secretKey=SK
refuses "refuses a blob key beside an existing Secret" --set blobs.s3.endpoint=http://rustfs:9000 --set blobs.s3.bucket=moor --set blobs.s3.accessKey=AK --set blobs.s3.secretKey=SK
refuses "refuses an unknown blob store option" --set blobs.s3.nope=1
refuses "refuses an unknown blob store kind" --set blobs.gcs.bucket=moor

check "no runner by default" "$(printf '%s\n' "$out" | pick 'select(.metadata.name == "moor-runner") | .kind')" ""
set -- --set runner.enabled=true --set runner.image.repository=x --set runner.image.tag=y --set runner.boxhostImage=bh:1 \
	--set runner.portal=https://portal.example.org --set runner.id=r1 --set runner.joinSecret=runner-join
rn=$(render "$@")
rdep() { printf '%s\n' "$rn" | pick "select(.metadata.name == \"moor-runner\" and .kind == \"Deployment\") | .spec.template.spec.$1"; }
check "runner renders three objects" "$(printf '%s\n' "$rn" | pick 'select(.metadata.name | test("^moor-runner")) | .kind' | sort | tr '\n' ' ')" "Deployment PersistentVolumeClaim ServiceAccount "
check "runner args" "$(rdep 'containers[0].args | join(" ")')" "-provider kube -namespace moor-boxes -uid 1000 -boxhost-image bh:1 -slots 4 -key /var/lib/moor-runner/runner.key -portal wss://portal.example.org/runner/link -id r1"
check "runner links over ws to an http portal" "$(render "$@" --set runner.portal=http://portal.ns.svc/ | pick 'select(.metadata.name == "moor-runner" and .kind == "Deployment") | .spec.template.spec.containers[0].args[-3]')" ws://portal.ns.svc/runner/link
check "join runs before the runner" "$(rdep 'initContainers[0].name')" join
check "join runs only without a key" "$(rdep 'initContainers[0].command | join(" ")')" "sh -c"
check "join enrols and stops" "$(rdep 'initContainers[0].args[0]')" '[ -s "$KEY" ] || exec moor-runner join -enrol-only -portal "$PORTAL" -id "$ID" -name "$NAME" -token "$TOKEN" -key "$KEY"'
jenv() { rdep "initContainers[0].env[] | select(.name == \"$1\") | $2"; }
check "join portal, id and key" "$(jenv PORTAL .value) $(jenv ID .value) $(jenv KEY .value)" "https://portal.example.org r1 /var/lib/moor-runner/runner.key"
check "join names the host after the release" "$(jenv NAME .value)" portal
check "join name from values" "$(render "$@" --set runner.name=cluster-a | pick 'select(.metadata.name == "moor-runner" and .kind == "Deployment") | .spec.template.spec.initContainers[0].env[] | select(.name == "NAME") | .value')" cluster-a
check "join token from the named Secret" "$(jenv TOKEN '.valueFrom.secretKeyRef.name + " " + .valueFrom.secretKeyRef.key')" "runner-join token"
check "runner pod writes its claim as uid 1000" "$(rdep 'securityContext | "\(.runAsUser) \(.fsGroup) \(.fsGroupChangePolicy)"')" "1000 1000 OnRootMismatch"
check "join writes the key to the state claim" "$(rdep 'initContainers[0].volumeMounts[0] | .name + " " + .mountPath')" "state /var/lib/moor-runner"
refuses "refuses a runner without an image" --set runner.enabled=true
refuses "refuses a runner without a boxhost image" --set runner.enabled=true --set runner.image.repository=x --set runner.image.tag=y
vmargs() { render "$@" --set runner.podShape=vm --set runner.vmhostImage=vh:1 | pick 'select(.metadata.name == "moor-runner" and .kind == "Deployment") | .spec.template.spec.containers[0].args | join(" ")'; }
check "vm runner args" "$(vmargs "$@")" "-provider kube -namespace moor-boxes -pod-shape vm -vmhost-image vh:1 -guest-memory 16Gi -pod-storage-max 60Gi -disk-step 20Gi -disk-grow-below 5Gi -slots 4 -key /var/lib/moor-runner/runner.key -portal wss://portal.example.org/runner/link -id r1"
check "vm runner guest memory from values" "$(vmargs "$@" --set runner.guestMemory=4Gi | grep -o -- '-guest-memory [^ ]*')" "-guest-memory 4Gi"
check "vm runner disk growth from values" "$(vmargs "$@" --set runner.podStorageMax=90Gi --set runner.diskStep=30Gi --set runner.diskGrowBelow=8Gi | grep -o -- '-pod-storage-max.*-disk-grow-below [^ ]*')" "-pod-storage-max 90Gi -disk-step 30Gi -disk-grow-below 8Gi"
refuses "refuses a vm runner without a vmhost image" "$@" --set runner.podShape=vm
refuses "refuses an unknown pod shape" "$@" --set runner.podShape=nope
refuses "refuses a runner id without a join Secret" "$@" --set runner.joinSecret=
refuses "refuses a runner without a portal" "$@" --set runner.portal=
an=$(render "$@" --set runner.id= --set runner.joinSecret=)
adep() { printf '%s\n' "$an" | pick "select(.metadata.name == \"moor-runner\" and .kind == \"Deployment\") | .spec.template.spec.$1"; }
check "approval: runner args name no id or key" "$(adep 'containers[0].args | join(" ")')" "-provider kube -namespace moor-boxes -uid 1000 -boxhost-image bh:1 -slots 4 -portal wss://portal.example.org/runner/link"
check "approval: join asks with the portal alone" "$(adep 'initContainers[0].args[0]')" 'for k in "$XDG_DATA_HOME"/moor-runner/*/runner.key; do [ -s "$k" ] && exit 0; done; exec moor-runner join -enrol-only -portal "$PORTAL" -name "$NAME"'
check "approval: join env holds no id or token" "$(adep 'initContainers[0].env[].name' | tr '\n' ' ')" "PORTAL NAME XDG_DATA_HOME "
check "approval: join and runner keep the host on the claim" "$(adep 'initContainers[0].env[2].value') $(adep 'containers[0].env[0] | .name + "=" + .value')" "/var/lib/moor-runner XDG_DATA_HOME=/var/lib/moor-runner"
check "approval is the default without an id" "$(render --set runner.enabled=true --set runner.image.repository=x --set runner.image.tag=y --set runner.boxhostImage=bh:1 --set runner.portal=https://portal.example.org | pick 'select(.metadata.name == "moor-runner" and .kind == "Deployment") | .spec.template.spec.initContainers[0].env | length')" 3
refuses "refuses a portal that is no http address" "$@" --set runner.portal=portal.example.org

[ "$fails" -eq 0 ] || { echo "chart-test: $fails failed" >&2; exit 1; }
echo "chart-test: all passed"
