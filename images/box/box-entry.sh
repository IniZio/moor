#!/bin/sh
run=/run/user/$(id -u)
# A Box from a warm image starts with the runtime files its build Box left, such as the redirect's ready marker.
rm -rf $run/*
mkdir -p $run
for i in $(seq 1 100); do [ -f /keys/id.pub ] && [ -f /ca/bundle.pem ] && break; sleep 0.2; done
c=/usr/local/share/ca-certificates/moor-proxy-$(sha256sum </ca/ca.crt | cut -c1-16).crt
[ -f $c ] || { rm -f /usr/local/share/ca-certificates/moor-proxy*.crt; cp /ca/ca.crt $c && unshare -r update-ca-certificates >/dev/null; }
mkdir -p $HOME/.ssh $HOME/.cache/pnpm-store $HOME/.cache/uv
[ -f $HOME/.ssh/hostkey ] || ssh-keygen -q -t ed25519 -N '' -f $HOME/.ssh/hostkey
cp /keys/id.pub $HOME/.ssh/authorized_keys; chmod 600 $HOME/.ssh/authorized_keys
cat > $HOME/.ssh/ns-shell <<'EOF'
#!/bin/sh
echo 800 >/proc/self/oom_score_adj
for i in $(seq 1 150); do [ -S /run/user/$(id -u)/docker.sock ] && break; sleep 0.2; done
w=/proc/$(cat /run/user/$(id -u)/docker.pid)/root/sys/fs/cgroup/work/cgroup.procs
[ ! -w "$w" ] || echo $$ >"$w"
. $HOME/.ssh/session-env
[ $# -gt 0 ] || set -- ${SSH_ORIGINAL_COMMAND:+-c "$SSH_ORIGINAL_COMMAND"}
[ $# -gt 0 ] || cd /workspace 2>/dev/null
exec nsenter -U --preserve-credentials -t "$(cat /run/user/$(id -u)/docker.pid)" /bin/bash "$@"
EOF
chmod 755 $HOME/.ssh/ns-shell
# A runner older than this image names no lists, and gives these.
export BOX_TRUST="${BOX_TRUST:-SSL_CERT_FILE NODE_EXTRA_CA_CERTS REQUESTS_CA_BUNDLE}" BOX_PROXIES="${BOX_PROXIES:-HTTPS_PROXY HTTP_PROXY NO_PROXY}"
own=/usr/local/share/moor
mkdir -p $own
openssl pkcs12 -export -nokeys -jdktrust anyExtendedKeyUsage -in /ca/bundle.pem -passout pass:changeit -out $own/bundle.p12
chmod 644 $own/bundle.p12
export BOX_JAVA_TRUST="-Djavax.net.ssl.trustStore=$own/bundle.p12 -Djavax.net.ssl.trustStorePassword=changeit -Djavax.net.ssl.trustStoreType=PKCS12"
up=${HTTPS_PROXY#http://}
pass=${up%@*} at=${up##*@}
java="$BOX_JAVA_TRUST -Djdk.http.auth.tunneling.disabledSchemes="
gradle=$java maven=
for s in https http; do
  gradle="$gradle -D$s.proxyHost=${at%:*} -D$s.proxyPort=${at##*:} -D$s.proxyUser=${pass%%:*} -D$s.proxyPassword=${pass#*:}"
  maven="$maven<proxy><id>$s</id><protocol>$s</protocol><host>${at%:*}</host><port>${at##*:}</port><username>${pass%%:*}</username><password>${pass#*:}</password><nonProxyHosts>localhost|127.*|[::1]</nonProxyHosts></proxy>"
done
echo "<settings><proxies>$maven</proxies></settings>" >$HOME/.ssh/maven-settings.xml
# The environment of every agent shell session and of the setup line and execs started outside one, as one file.
put() { printf "export %s='%s'\n" "$1" "$(printf %s "$2" | sed "s/'/'\\\\''/g")"; }
for kv in PATH=/opt/mise/shims:/opt/mise/gobin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin \
  GOBIN=/opt/mise/gobin \
  MISE_DATA_DIR=/opt/mise \
  MISE_CONFIG_DIR=/opt/mise/config \
  MISE_STATE_DIR=/opt/mise/state \
  MISE_CACHE_DIR=$HOME/.cache/mise \
  MISE_YES=1 \
  MISE_ALL_COMPILE=false \
  MISE_TRUSTED_CONFIG_PATHS=/workspace \
  npm_config_store_dir=$HOME/.cache/pnpm-store \
  UV_CACHE_DIR=$HOME/.cache/uv \
  DOCKER_HOST=unix://$run/docker.sock \
  DOCKER_BUILDKIT=1 \
  DISPLAY=:0 \
  AGENT_BROWSER_NO_XVFB=1 \
  AGENT_BROWSER_NO_VERSION_CHECK=1 \
  AGENT_BROWSER_SCREENSHOT_DIR=/share/shots \
  AGENT_BROWSER_PROXY=$HTTPS_PROXY \
  AGENT_BROWSER_CA_CERT=/ca/ca.crt \
  AGENT_BROWSER_ARGS=--disable-features=Translate,OptimizationHints,--gaia-url=http://127.0.0.1:9/ \
  LANG=C.UTF-8 \
  NODE_USE_ENV_PROXY=1; do
  put "${kv%%=*}" "${kv#*=}"
done >$HOME/.ssh/session-env.new
{
  for n in $BOX_TRUST $BOX_PROXIES $BOX_ENV; do eval "put $n \"\$$n\""; done
  put GRADLE_OPTS "$gradle${GRADLE_OPTS:+ $GRADLE_OPTS}"
  put MAVEN_OPTS "$java -Dmaven.resolver.transport=wagon${MAVEN_OPTS:+ $MAVEN_OPTS}"
  put MAVEN_ARGS "-gs $HOME/.ssh/maven-settings.xml${MAVEN_ARGS:+ $MAVEN_ARGS}"
} >>$HOME/.ssh/session-env.new
mv $HOME/.ssh/session-env.new $HOME/.ssh/session-env
cat > $HOME/.ssh/sshd_config <<EOF
Port 2222
HostKey $HOME/.ssh/hostkey
PidFile none
UsePAM no
StrictModes no
PasswordAuthentication no
PerSourcePenalties no
AuthorizedKeysFile $HOME/.ssh/authorized_keys
ForceCommand $HOME/.ssh/ns-shell
Subsystem sftp /usr/lib/openssh/sftp-server
EOF
rm -f /tmp/.X0-lock /tmp/.X11-unix/X0
(Xvfb :0 -screen 0 1920x1080x24 -nolisten tcp >>$run/desktop.log 2>&1 &)
( (
  until [ -S /tmp/.X11-unix/X0 ]; do sleep 0.05; done
  exec box-desktop >>$run/desktop.log 2>&1
) & )
/usr/sbin/sshd -D -e -f $HOME/.ssh/sshd_config &
( (
  for i in $(seq 1 300); do [ -S $run/docker.sock ] && break; sleep 0.2; done
  px=${HTTPS_PROXY##*@}; px=${px%%:*}
  ns="nsenter -U -n --preserve-credentials -t $(cat $run/docker.pid)"
  for chain in PREROUTING OUTPUT; do
    $ns iptables -w -t nat -I $chain -d 198.18.0.1 -p tcp --dport 443 -j DNAT --to-destination $px:8443 \
      && $ns iptables -w -t nat -I $chain -d 198.18.0.1 -p tcp --dport 80 -j DNAT --to-destination $px:8088 || exit 1
  done
  nsenter -U -m --preserve-credentials -t $(cat $run/docker.pid) unshare -C mount -t cgroup2 none /sys/fs/cgroup || :
  touch $run/redirect-ready
) & )
exec dockerd-entrypoint.sh dockerd ${BOX_DNS:+--dns $BOX_DNS} ${EXTRA_DOCKERD:-} --host=unix://$run/docker.sock --host-gateway-ip=10.0.2.2 --mtu=1280 --default-network-opt bridge=com.docker.network.driver.mtu=1280 --bip=192.168.231.1/24 --default-address-pool base=10.231.0.0/16,size=24
