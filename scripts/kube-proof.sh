#!/bin/sh
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
KP_DIR=${KP_DIR:-/root/kproof}
node=kproof-k3s ns=kproof boxns=moor-boxes hdr='X-Forwarded-Email: kproof@example.org'
api=127.0.0.1:16444 web=http://127.0.0.1:18480
# KPROOF_SHAPE=vm runs each task pod as moor-vmhost, whose cloud-hypervisor guest runs the task's dockerd.
shape=${KPROOF_SHAPE:-boxhost}
case $shape in boxhost | vm) ;; *) echo "KPROOF_SHAPE=$shape: want boxhost or vm" >&2; exit 2 ;; esac
export KUBECONFIG="$KP_DIR/kubeconfig" PATH="$KP_DIR/bin:$PATH"
mkdir -p "$KP_DIR/bin"

say() { echo "kproof: $*"; }
pass() { echo "PASS $*"; }
fail() { echo "FAIL $*"; exit 1; }
freegb() { df -BG --output=avail /root | tail -1 | tr -dc 0-9; }
gate() { # gate <min GB>: stop under the floor
	f=$(freegb); [ "$f" -ge "$1" ] || fail "disk: $f GB free under /root, need $1"; say "disk: $f GB free"
}
k() { kubectl "$@"; }
kb() { kubectl -n "$boxns" "$@"; }
kn() { kubectl -n "$ns" "$@"; }
import() { # import <image>: into the node, then off the lane's Docker
	docker save "$1" | docker exec -i "$node" ctr -n k8s.io images import - >/dev/null
	case $1 in kproof-*) docker rmi -f "$1" >/dev/null ;; esac
	gate 3
}
tools() {
	[ -x "$KP_DIR/bin/kubectl" ] || docker cp "$node:/bin/k3s" "$KP_DIR/bin/kubectl"
	[ -x "$KP_DIR/bin/helm" ] || {
		v=v3.19.0 t=$KP_DIR/helm.tgz
		curl -fsSL -o "$t" "https://get.helm.sh/helm-$v-linux-amd64.tar.gz"
		echo "$(curl -fsSL "https://get.helm.sh/helm-$v-linux-amd64.tar.gz.sha256sum" | cut -d' ' -f1)  $t" | sha256sum -c - >/dev/null
		tar -xzf "$t" -C "$KP_DIR/bin" --strip-components=1 linux-amd64/helm && rm "$t"
	}
}

node_up() {
	[ -n "$(docker ps -aq -f name=^$node$)" ] || docker run -d --name "$node" --privileged --cgroupns=host --tmpfs /run --tmpfs /var/run \
		-p "$api:6443" -p 127.0.0.1:18480:30080 -v kproof-k3s-data:/kproof rancher/k3s:v1.35.3-k3s1 server \
		--disable=traefik --disable=metrics-server --tls-san=127.0.0.1 --data-dir=/kproof/k3s \
		--kubelet-arg=root-dir=/kproof/kubelet \
		--kubelet-arg=feature-gates=UserNamespacesSupport=true --kube-apiserver-arg=feature-gates=UserNamespacesSupport=true >/dev/null
	timeout 120 sh -c "until docker exec $node test -s /etc/rancher/k3s/k3s.yaml; do sleep 2; done"
	docker exec "$node" cat /etc/rancher/k3s/k3s.yaml | sed "s#https://127.0.0.1:6443#https://$api#" >"$KUBECONFIG"
	tools
	timeout 120 sh -c 'until kubectl get nodes -o name 2>/dev/null | grep -q node/; do sleep 2; done'
	k wait node --all --for=condition=Ready --timeout=120s >/dev/null
	docker exec "$node" iptables -t mangle -C FORWARD -o eth0 -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --set-mss 1240 2>/dev/null ||
		docker exec "$node" iptables -t mangle -A FORWARD -o eth0 -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --set-mss 1240
	[ "$shape" != vm ] || kvm
}

kvm() { # the node's own /dev/kvm as a team node has it, root:994 0660, and the device plugin that hands it to task pods
	lane=$(stat -c '%a %U:%G' /dev/kvm)
	docker exec "$node" sh -c 'chgrp 994 /dev/kvm && chmod 0660 /dev/kvm'
	[ "$(stat -c '%a %U:%G' /dev/kvm)" = "$lane" ] || fail "kvm: the lane's /dev/kvm went from $lane to $(stat -c '%a %U:%G' /dev/kvm)"
	k apply -f "$root/deploy/cluster-test/kvm-device-plugin.yaml" >/dev/null
	timeout 180 sh -c "until kubectl get node -o jsonpath='{.items[0].status.allocatable}' | grep -q devic.es/kvm; do sleep 3; done" ||
		fail "kvm: the node offers no devic.es/kvm: $(k -n kube-system logs ds/generic-device-plugin --tail=10 2>&1)"
	pass "kvm: node /dev/kvm $(docker exec "$node" stat -c '%a %u:%g' /dev/kvm), lane /dev/kvm $lane before and after, devic.es/kvm allocatable"
}

runner_image() {
	gate 10; (cd "$root" && make -s runner-binary && docker build -q -t kproof-runner:dev images/runner >/dev/null); import kproof-runner:dev
}

build() {
	node_up
	runner_image
	gate 10; docker build -q -t kproof-boxhost:dev "$root/images/boxhost" >/dev/null
	podimg=boxhost; [ "$shape" != vm ] || podimg=vmhost
	if [ "$shape" = vm ]; then
		docker build -q --build-arg BOXHOST=kproof-boxhost:dev -t kproof-boxvm:dev "$root/images/boxvm" >/dev/null
		(cd "$root" && make -s vmhost-binary) && docker build -q --build-arg BOXVM=kproof-boxvm:dev -t kproof-vmhost:dev "$root/images/vmhost" >/dev/null
		docker rmi -f kproof-boxhost:dev kproof-boxvm:dev >/dev/null; import kproof-vmhost:dev
	else
		import kproof-boxhost:dev
	fi
	gate 10; c=$KP_DIR/portal-ctx; mkdir -p "$c"
	(cd "$root" && make -s internal/web/static/app.css && CGO_ENABLED=0 go build -trimpath -o "$c/portal" ./cmd/portal)
	printf '%s\n' 'FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5' \
		'COPY portal /portal' 'USER 65532:65532' 'ENTRYPOINT ["/portal"]' >"$c/Dockerfile"
	docker build -q -t kproof-portal:dev "$c" >/dev/null; rm -rf "$c"; import kproof-portal:dev
	import postgres:17
	n=$(docker exec "$node" ctr -n k8s.io images ls -q | grep -c 'kproof-\|postgres:17')
	[ "$n" -ge 4 ] || fail "build: $n images in the node"
	pass "build: kproof-runner, kproof-$podimg, kproof-portal and postgres:17 in the node"
}

helm_portal() { # helm_portal <runner id or empty>: the task images, box-pod among them, come from ghcr at KP_TASK_TAG
	ia=ghcr.io/inizio/moor tag=${KP_TASK_TAG:?set KP_TASK_TAG to a release that publishes the task images}
	pod=-pod; memflag=-pod-memory memval=${KP_POD_MEMORY:-6Gi}
	[ "$shape" != vm ] || { pod=; memflag=-guest-memory memval=${KP_GUEST_MEMORY:-4Gi}; }
	set -- portal "$root/deploy/chart" -n "$ns" --wait="$([ -n "$1" ] && echo false || echo true)" --timeout 4m --set image.repository=kproof-portal --set image.tag=dev \
		--set image.pullPolicy=Never --set replicaCount=1 --set podDisruptionBudget.enabled=false --set service.type=NodePort \
		--set service.nodePort=30080 --set portal.userHeader=X-Forwarded-Email --set portal.publicURL=http://portal.$ns.svc \
		--set secrets.existingSecret=portal-secrets \
		--set-string portal.runnerArgs="-box-image $ia-box$pod:$tag -desk-image $ia-desk$pod:$tag -relay-image $ia-relay:$tag -proxy-image $ia-proxy:$tag" \
		--set-json 'extraEnv=[{"name":"PORTAL_CPU_FLOOR","value":"0"},{"name":"PORTAL_SWAP_FLOOR","value":"0"}]' \
		--set runner.enabled="$([ -n "$1" ] && echo true || echo false)" --set runner.image.repository=kproof-runner \
		--set runner.image.tag=dev --set runner.image.pullPolicy=Never --set runner.boxhostImage=kproof-boxhost:dev --set runner.podShape="$shape" \
		--set runner.vmhostImage=kproof-vmhost:dev --set runner.slots=1 \
		--set runner.portal=http://portal.$ns.svc --set-string runner.id="$1" --set runner.joinSecret=kproof-join --set runner.name=kproof \
		--set-json 'runner.extraArgs=["'"$memflag"'","'"$memval"'","-pod-cpu","2","-pod-storage","15Gi"]'
	helm upgrade --install "$@" >/dev/null
}

deploy() {
	for n in "$ns" "$boxns"; do k create namespace "$n" --dry-run=client -o yaml | k apply -f - >/dev/null
		k label namespace "$n" pod-security.kubernetes.io/enforce=privileged --overwrite >/dev/null; done
	if ! kn get secret portal-secrets >/dev/null 2>&1; then
		pg=$(openssl rand -hex 12)
		kn create secret generic postgres-auth --from-literal=password="$pg" >/dev/null
		kn create secret generic portal-secrets --from-literal=database-url="postgres://postgres:$pg@postgres:5432/postgres?sslmode=disable" \
			--from-literal=secret-key="$(openssl rand -base64 32)" --from-literal=internal-secret="$(openssl rand -hex 16)" >/dev/null
	fi
	sed 's/image: postgres:17/image: postgres:17\n      imagePullPolicy: Never/' "$root/deploy/cluster-test/postgres.yaml" | kn apply -f - >/dev/null
	kn wait --for=condition=Ready pod/postgres --timeout=120s >/dev/null
	# The README's Role and RoleBinding, by hand as a teammate applies them.
	kb create role moor-runner --verb=get,list,watch,create,update,patch,delete --resource=pods,persistentvolumeclaims 2>/dev/null || true
	kb create role moor-runner-exec --verb=create,get --resource=pods/exec,pods/portforward 2>/dev/null || true
	kb create rolebinding moor-runner --role=moor-runner --serviceaccount=$ns:moor-runner 2>/dev/null || true
	kb create rolebinding moor-runner-exec --role=moor-runner-exec --serviceaccount=$ns:moor-runner 2>/dev/null || true
	id=$(cat "$KP_DIR/runner-id" 2>/dev/null || true)
	if [ -z "$id" ]; then
		helm_portal ""
		timeout 60 sh -c "until curl -fsS -o /dev/null $web/readyz; do sleep 2; done" || fail "deploy: portal not reachable on $web"
		add=$(curl -fsS -X POST -H "$hdr" -H 'Accept: application/json' "$web/api/hosts")
		id=$(echo "$add" | sed -n 's/.* -id \([^ "]*\).*/\1/p'); tok=$(echo "$add" | sed -n 's/.* -token \([^ "]*\).*/\1/p')
		{ [ -n "$id" ] && [ -n "$tok" ]; } || fail "deploy: no join command in $add"
		# The chart's join init container reads the token from this Secret and writes the key to the runner's claim.
		kn create secret generic kproof-join --from-literal=token="$tok" --dry-run=client -o yaml | kn apply -f - >/dev/null
		echo "$id" >"$KP_DIR/runner-id"
	fi
	helm_portal "$id"
	kn rollout status deploy/moor-runner --timeout=180s >/dev/null
	timeout 120 sh -c "until curl -fsS -H '$hdr' -H 'Accept: application/json' $web/api/hosts | grep -q '\"state\":\"linked\"'; do sleep 3; done" ||
		{ kn logs deploy/moor-runner --tail=30; curl -sS -H "$hdr" -H 'Accept: application/json' "$web/api/hosts" | head -c 800; fail "deploy: runner $id not online"; }
	pass "deploy: portal and runner $id linked ($(kn get pods -o name | tr '\n' ' '))"
}

token() {
	[ -s "$KP_DIR/svc-token" ] || curl -fsS -X POST -H "$hdr" -H 'Content-Type: application/json' -d '{"name":"kproof"}' "$web/api/service-tokens" |
		sed -n 's/.*"token":"\([^"]*\)".*/\1/p' >"$KP_DIR/svc-token"
	cat "$KP_DIR/svc-token"
}
rest() { curl -fsS -H "Authorization: Bearer $(token)" -H 'Accept: application/json' -H 'Content-Type: application/json' "$@"; }
mcp() { # mcp <tool> <json args>: one tools/call over a fresh MCP session
	h=$KP_DIR/mcp.h; u=$web/mcp; a="Accept: application/json, text/event-stream"
	curl -fsS -D "$h" -o /dev/null -H "Authorization: Bearer $(token)" -H "$a" -H 'Content-Type: application/json' \
		-d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"kproof","version":"1"}}}' "$u"
	sid=$(sed -n 's/^[Mm]cp-[Ss]ession-[Ii]d: *\([^\r]*\).*/\1/p' "$h")
	curl -fsS -o /dev/null -H "Authorization: Bearer $(token)" -H "$a" -H 'Content-Type: application/json' -H "Mcp-Session-Id: $sid" -d '{"jsonrpc":"2.0","method":"notifications/initialized"}' "$u" || true
	curl -fsS -H "Authorization: Bearer $(token)" -H "$a" -H 'Content-Type: application/json' -H "Mcp-Session-Id: $sid" \
		-d '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"'"$1"'","arguments":'"$2"'}}' "$u"
}
state() { rest "$web/api/boxes" | tr '{' '\n' | grep '"name":"kp"' | sed -n 's/.*"state":"\([^"]*\)".*/\1/p'; }
wait_state() { # wait_state <state> <seconds>
	timeout "$2" sh -c "until [ \"\$(sh '$0' _state)\" = '$1' ]; do sleep 5; done" || { kn logs deploy/moor-runner --tail=40; fail "Box state $(state), want $1"; }
}
pod() { kb get pod -l moor.product=moor -o "$@" 2>/dev/null; }
pvc() { kb get pvc -l moor.product=moor -o name 2>/dev/null; }

box() {
	rest -X POST -d '{"name":"kp"}' "$web/api/boxes" >"$KP_DIR/box.json" || true
	say "made: $(cat "$KP_DIR/box.json")"
	wait_state running 900
	# shellcheck disable=SC2016 # the Box expands $(hostname)
	out=$(mcp box_exec '{"name":"kp","command":"echo kproof-$(hostname) > kproof.txt; pwd; cat kproof.txt; id -u","wait_seconds":60}')
	say "box_exec: $(echo "$out" | sed -n 's/.*"text":"\([^"]*\)".*/\1/p' | head -c 400)"
	say "pod: $(pod wide | tr -s ' ' | tr '\n' ';')"
	users=$(pod jsonpath='{.items[0].spec.hostUsers}')
	say "labels: $(pod jsonpath='{.items[0].metadata.labels}') hostUsers: $users"
	echo "$out" | grep -q 'kproof-' || fail "box: $out"
	if [ "$shape" = vm ]; then
		guest=$(pd info --format '{{.Name}} {{.KernelVersion}} {{.MemTotal}} {{.NCPU}}')
		say "guest: $guest parts: $(parts)"
		{ [ "$users" = true ] && [ "${guest%% *}" = boxvm ] && parts | grep -q -- '-box Up'; } || fail "box: hostUsers $users, guest $guest"
		pass "box: Box kp running in the guest of pod $(pod name) (dockerd on $guest), file written"
		return
	fi
	[ "$users" = false ] || fail "box: hostUsers $users"
	pass "box: Box kp running in pod $(pod name), hostUsers false, file written"
}
pd() {
	set -- "$@"; [ "$shape" != vm ] || set -- -H tcp://127.0.0.1:2375 "$@"
	kb exec "$(pod name | cut -d/ -f2)" -- docker "$@"
}
parts() { pd ps --format '{{.Names}} {{.Status}}' | tr '\n' ';'; }
sleepb() {
	rest -X POST "$web/api/boxes/kp/sleep" >/dev/null
	wait_state asleep 300
	timeout 120 sh -c "while kubectl -n $boxns get pod -l moor.product=moor -o name | grep -q .; do sleep 3; done" || fail "sleep: pod still there: $(pod name)"
	[ -n "$(pvc)" ] || fail "sleep: claim gone"
	pass "sleep: pod gone, claim kept: $(pvc)"
}
wake() {
	rest -X POST "$web/api/boxes/kp/start" >/dev/null
	wait_state running 600
	out=$(mcp box_exec '{"name":"kp","command":"cat kproof.txt","wait_seconds":60}')
	say "pod: $(pod name) parts: $(parts)"
	echo "$out" | grep -q 'kproof-' || fail "wake: $out"
	pass "wake: pod back, kproof.txt kept: $(echo "$out" | grep -o 'kproof-[a-z0-9-]*' | head -1)"
}
move() {
	[ "$shape" = vm ] || fail "move: KPROOF_SHAPE=vm only"
	p=$(pod name | cut -d/ -f2)
	# shellcheck disable=SC2016 # the guest's sh expands $i
	[ "$(pd inspect -f '{{.State.Running}}' kpcount 2>/dev/null)" = true ] || { pd rm -f kpcount >/dev/null 2>&1; pd run -d --name kpcount busybox sh -c 'i=0; while :; do echo "n=$i"; i=$((i+1)); sleep 1; done' >/dev/null; }
	sleep 3; before=$(pd logs --tail 1 kpcount)
	[ -z "${KP_HIBERNATE_BY:-}" ] || kb exec "$p" -- sh -c "echo $KP_HIBERNATE_BY >/var/lib/moor/hibernate-by"
	kb logs -f "$p" >"$KP_DIR/old.log" 2>&1 &
	t=$(date +%s); kb delete pod "$p" --wait=true >/dev/null; say "delete pod $p: $(($(date +%s) - t)) s, counter was $before"
	grep 'moor-vmhost:' "$KP_DIR/old.log" | tail -4
	# The runner does not notice the pod went, so the Box is slept and woken, which makes the next pod.
	rest -X POST "$web/api/boxes/kp/sleep" >/dev/null; wait_state asleep 300
	t=$(date +%s); rest -X POST "$web/api/boxes/kp/start" >/dev/null
	timeout 300 sh -c "until kubectl -n $boxns get pod -l moor.product=moor -o name | grep -q .; do sleep 1; done" || fail "move: no new pod"
	kb wait --for=condition=Ready pod -l moor.product=moor --timeout=600s >/dev/null; wait_state running 600
	say "wake: $(($(date +%s) - t)) s to running"
	q=$(pod name | cut -d/ -f2); kb logs "$q" 2>&1 | grep 'moor-vmhost:' | tail -4
	wake=$(kb exec "$q" -- cat /var/lib/moor/wake.json); say "wake.json: $wake"
	sleep 2; after=$(pd logs --tail 1 kpcount 2>&1); st=$(pd inspect -f '{{.State.Status}}' kpcount)
	net=$(pd run --rm busybox sh -c 'wget -q -T10 -O- http://example.com | grep -o "<title>.*</title>"' 2>&1)
	say "counter before $before after $after ($st), egress $net, guest clock $(pd run --rm busybox date +%s) pod clock $(date +%s)"
	snap=$(kb exec "$q" -- sh -c 'ls /var/lib/moor; df -h /var/lib/moor-scratch | tail -1')
	say "volume after wake: $(echo "$snap" | tr '\n' ' ')"
	if [ -n "${KP_HIBERNATE_BY:-}" ]; then
		echo "$wake" | grep -q 'abandoned for time' || fail "move: $wake"
		pass "move: cold boot in $q, reason recorded: $wake"
	else
		{ echo "$wake" | grep -q '"restored":true' && [ "$st" = running ] && [ "${after#n=}" -gt "${before#n=}" ]; } || fail "move: $wake, counter $before then $after ($st)"
		pass "move: $p hibernated, $q restored, counter $before then $after, docker answers, egress $net"
	fi
}
trim() { # 3 GiB written in the Box and deleted leaves the disk file on the claim once the guest is trimmed
	[ "$shape" = vm ] || fail "trim: KPROOF_SHAPE=vm only"
	p=$(pod name | cut -d/ -f2)
	used() { kb exec "$p" -- du -m /var/lib/moor/rootfs.ext4 | cut -f1; }
	claim() { kb exec "$p" -- df -BM --output=used /var/lib/moor | tail -1 | tr -dc 0-9; }
	inbox() { o=$(mcp box_exec '{"name":"kp","command":"'"$1"'","wait_seconds":120}'); echo "$o" | grep -q "$2" || fail "trim: $o"; }
	kb exec "$p" -- moor-vmhost trim; a=$(used) ca=$(claim)
	inbox 'dd if=/dev/urandom of=big bs=1M count=3072 2>/dev/null; sync; stat -c size=%s big' size=3221225472; b=$(used) cb=$(claim)
	inbox 'rm big; sync; echo gone' gone; sleep 6; c=$(used)
	kb exec "$p" -- moor-vmhost trim; d=$(used) cd=$(claim)
	say "rootfs.ext4 MiB on the claim: before $a, 3 GiB written $b, deleted $c, trimmed $d; claim used MiB $ca, $cb, $cd; file size $(kb exec "$p" -- stat -c %s /var/lib/moor/rootfs.ext4)"
	{ [ $((b - a)) -gt 2900 ] && [ $((c - a)) -gt 2900 ] && [ $((d - a)) -lt 300 ]; } || fail "trim: the disk file did not grow and fall back"
	pass "trim: the disk file grew $((b - a)) MiB and fell back to $((d - a)) MiB over its start"
}
evict() {
	p=$(pod name | cut -d/ -f2); t=$(date +%s)
	kb delete pod "$p" --wait=true >/dev/null; say "deleted pod $p in $(($(date +%s) - t)) s, claim moor.pod=$(kb get pvc "$p" -o jsonpath='{.metadata.labels.moor\.pod}')"
	timeout 300 sh -c "until kubectl -n $boxns get pod -l moor.product=moor -o name | grep -q .; do sleep 1; done" || fail "evict: no new pod"
	kb wait --for=condition=Ready pod -l moor.product=moor --timeout=600s >/dev/null; say "pod $p back and Ready $(($(date +%s) - t)) s after the delete"
	[ "$shape" != vm ] || say "wake.json: $(kb exec "$p" -- cat /var/lib/moor/wake.json 2>&1)"
	i=0; until out=$(mcp box_exec '{"name":"kp","command":"cat kproof.txt","wait_seconds":60}'); echo "$out" | grep -q 'kproof-' || [ $i -ge 12 ]; do sleep 5; i=$((i + 1)); done
	say "box_exec answered after $((i * 5)) s of retries; runner: $(kn logs deploy/moor-runner --since=15m | grep 'made again a pod' | tail -1)"
	echo "$out" | grep -q 'kproof-' || { kn logs deploy/moor-runner --since=10m | grep WARN | tail -5; fail "evict: $out"; }
	pass "evict: runner made pod $p again by itself, Box state $(state), kproof.txt kept, parts $(parts)"
}
down() {
	rest -X DELETE "$web/api/boxes/kp" >/dev/null
	timeout 300 sh -c "while kubectl -n $boxns get pod,pvc -l moor.product=moor -o name | grep -q .; do sleep 3; done" || fail "down: left $(pod name) $(pvc)"
	pass "down: no task pod, no claim in $boxns"
}
clean() {
	docker rm -f "$node" 2>/dev/null || true
	docker volume rm kproof-k3s-data 2>/dev/null || true
	rm -rf "$KP_DIR"
	docker rmi -f kproof-runner:dev kproof-boxhost:dev kproof-boxvm:dev kproof-vmhost:dev kproof-portal:dev 2>/dev/null || true
	left=$({ docker ps -a --format '{{.Names}}'; docker images --format '{{.Repository}}'; docker volume ls -q; } | grep kproof || true)
	{ [ -z "$left" ] && [ ! -e "$KP_DIR" ]; } || fail "clean: left $left"
	pass "clean: nothing named kproof remains, $(freegb) GB free"
}

case ${1:-all} in
_state) state ;;
build) build ;; runner) runner_image; kn rollout restart deploy/moor-runner >/dev/null; kn rollout status deploy/moor-runner --timeout=120s ;; deploy) deploy ;; box) box ;; move) move ;; trim) trim ;; evict) evict ;; sleep) sleepb ;; wake) wake ;; down) down ;; clean) clean ;;
all) build; deploy; box; sleepb; wake; down ;;
*) echo "usage: kube-proof.sh all|build|deploy|box|move|trim|evict|sleep|wake|down|clean" >&2; exit 2 ;;
esac