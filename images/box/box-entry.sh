#!/bin/sh
# A Box from a warm image starts with the runtime files its build Box left, such as the redirect's ready marker.
rm -rf /run/user/1000/*
for i in $(seq 1 100); do [ -f /keys/id.pub ] && [ -f /ca/bundle.pem ] && break; sleep 0.2; done
# Debian's git ignores SSL_CERT_FILE. A name per certificate lets an apt JDK's hook, run as root by unshare, swap it too.
c=/usr/local/share/ca-certificates/moor-proxy-$(sha256sum </ca/ca.crt | cut -c1-16).crt
[ -f $c ] || { rm -f /usr/local/share/ca-certificates/moor-proxy*.crt; cp /ca/ca.crt $c && unshare -r update-ca-certificates >/dev/null; }
mkdir -p $HOME/.ssh $HOME/.cache/pnpm-store $HOME/.cache/uv
[ -f $HOME/.ssh/hostkey ] || ssh-keygen -q -t ed25519 -N '' -f $HOME/.ssh/hostkey
cp /keys/id.pub $HOME/.ssh/authorized_keys; chmod 600 $HOME/.ssh/authorized_keys
cat > $HOME/.ssh/ns-shell <<'EOF'
#!/bin/sh
for i in $(seq 1 150); do [ -S /run/user/1000/docker.sock ] && break; sleep 0.2; done
exec nsenter -U --preserve-credentials -t "$(cat /run/user/1000/docker.pid)" /bin/bash ${SSH_ORIGINAL_COMMAND:+-c "$SSH_ORIGINAL_COMMAND"}
EOF
chmod 755 $HOME/.ssh/ns-shell
NP=localhost,127.0.0.1,::1
SETTINGS_ENV=
for n in $BOX_ENV; do eval "v=\$$n"; SETTINGS_ENV="$SETTINGS_ENV \"$n=$v\""; done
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
SetEnv PATH=/opt/mise/shims:/opt/mise/gobin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin GOBIN=/opt/mise/gobin MISE_DATA_DIR=/opt/mise MISE_CONFIG_DIR=/opt/mise/config MISE_STATE_DIR=/opt/mise/state MISE_CACHE_DIR=$HOME/.cache/mise MISE_YES=1 MISE_ALL_COMPILE=false MISE_TRUSTED_CONFIG_PATHS=/workspace npm_config_store_dir=$HOME/.cache/pnpm-store UV_CACHE_DIR=$HOME/.cache/uv DOCKER_HOST=unix:///run/user/1000/docker.sock DOCKER_BUILDKIT=1 HTTPS_PROXY=$HTTPS_PROXY HTTP_PROXY=$HTTP_PROXY https_proxy=$HTTPS_PROXY http_proxy=$HTTP_PROXY NO_PROXY=$NP no_proxy=$NP AGENT_BROWSER_EXECUTABLE_PATH=/usr/bin/chromium AGENT_BROWSER_NO_VERSION_CHECK=1 AGENT_BROWSER_SCREENSHOT_DIR=/share/shots AGENT_BROWSER_PROXY=$HTTPS_PROXY AGENT_BROWSER_CA_CERT=/ca/ca.crt AGENT_BROWSER_ARGS=--disable-features=Translate,NetworkTimeServiceQuerying,OptimizationHints,--gaia-url=http://127.0.0.1:9/ LANG=C.UTF-8 NODE_USE_ENV_PROXY=1 SSL_CERT_FILE=$SSL_CERT_FILE NODE_EXTRA_CA_CERTS=$NODE_EXTRA_CA_CERTS REQUESTS_CA_BUNDLE=$REQUESTS_CA_BUNDLE$SETTINGS_ENV
EOF
/usr/sbin/sshd -D -e -f $HOME/.ssh/sshd_config &
(
  for i in $(seq 1 300); do [ -S /run/user/1000/docker.sock ] && break; sleep 0.2; done
  px=${HTTPS_PROXY##*@}; px=${px%%:*}
  ns="nsenter -U -n --preserve-credentials -t $(cat /run/user/1000/docker.pid)"
  $ns iptables -w -t nat -I PREROUTING -d 198.18.0.1 -p tcp --dport 443 -j DNAT --to-destination $px:8443 \
    && $ns iptables -w -t nat -I PREROUTING -d 198.18.0.1 -p tcp --dport 80 -j DNAT --to-destination $px:8088 \
    && touch /run/user/1000/redirect-ready
) &
exec dockerd-entrypoint.sh dockerd ${BOX_DNS:+--dns $BOX_DNS} ${EXTRA_DOCKERD:-} --host=unix:///run/user/1000/docker.sock --mtu=1280 --default-network-opt bridge=com.docker.network.driver.mtu=1280 --bip=192.168.231.1/24 --default-address-pool base=10.231.0.0/16,size=24
