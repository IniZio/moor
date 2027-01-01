FROM docker:29-dind-rootless@sha256:5e9c9ba41ba85de700f2b27e8fca05e85c05c68a5412ac7fd790b07fe039262f AS dind
FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS idesk
COPY desktop/idesk-fork.patch /tmp/
RUN sed -i 's/^Types: deb$/Types: deb deb-src/' /etc/apt/sources.list.d/debian.sources && apt-get update \
 && apt-get install -y --no-install-recommends dpkg-dev && apt-get build-dep -y --no-install-recommends idesk \
 && mkdir /src /out && cd /src && apt-get source -q idesk=0.7.5-9 && cd idesk-0.7.5 \
 && patch -p1 --fuzz=0 </tmp/idesk-fork.patch && grep -q '(pid = fork()) == 0' src/XDesktopContainer.cpp \
 && dpkg-buildpackage -b -uc -us && mv ../idesk_0.7.5-9_*.deb /out/idesk.deb
FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0
# BOX_UID is root in the agent's user namespace and owns the system directories; Docker hosts keep the default, which no host account has, and the pod variant builds with 1000 and 1001:64535 so all its ids fit a pod's 65536. Each layer sets ownership as it writes.
ARG BOX_UID=2000000000
ARG BOX_SUBUID=2000000001:65536
RUN apt-get update && apt-get install -y --no-install-recommends openssh-server openssh-client bash git curl wget less jq make \
      coreutils procps findutils grep sed tar xz-utils unzip ca-certificates build-essential chromium chromium-headless-shell libnss3-tools ffmpeg \
      fonts-dejavu fonts-noto-core fonts-noto-cjk fonts-noto-color-emoji fonts-liberation postgresql-client perl xvfb openbox x11vnc socat \
      iptables iproute2 fuse-overlayfs slirp4netns uidmap libcap2-bin pigz openssl util-linux \
 && rm -rf /var/lib/apt/lists/* /etc/ssh/ssh_host_* \
 && update-alternatives --set iptables /usr/sbin/iptables-legacy && update-alternatives --set ip6tables /usr/sbin/ip6tables-legacy \
 && groupadd -g $BOX_UID rootless && useradd -l -m -u $BOX_UID -g rootless -s /bin/bash -p '*' rootless \
 && for f in /etc/subuid /etc/subgid; do sed -i '/^rootless:/d' $f; echo "rootless:$BOX_SUBUID" >> $f; done \
 && mkdir -p /run/user /run/sshd /certs/client /workspace /cc /keys /opt/mise /home/rootless/.local/share/docker /home/rootless/.cache \
 && chmod 1777 /run/user /certs /certs/client \
 && find /usr /etc /var /opt /home /root /srv /mnt /media /run /workspace /cc /keys \( -path /etc/hosts -o -path /etc/hostname -o -path /etc/resolv.conf \) -prune \
      -o -exec chown -h rootless:rootless {} + \
 && chown 0:0 /usr/bin/newuidmap /usr/bin/newgidmap && chmod u-s /usr/bin/newuidmap /usr/bin/newgidmap \
 && setcap cap_setuid+ep /usr/bin/newuidmap && setcap cap_setgid+ep /usr/bin/newgidmap
COPY --from=dind --chown=rootless:rootless /usr/local/bin/ /usr/local/bin/
COPY --from=dind --chown=rootless:rootless /usr/local/libexec/docker /usr/local/libexec/docker
USER rootless
ARG MISE_VERSION=v2026.11.14
RUN curl -fsSL -o /tmp/m.tgz https://github.com/jdx/mise/releases/download/${MISE_VERSION}/mise-${MISE_VERSION}-linux-x64.tar.gz \
 && tar -xzf /tmp/m.tgz -C /tmp && install -m 755 /tmp/mise/bin/mise /usr/local/bin/mise && rm -rf /tmp/m.tgz /tmp/mise && mise --version
ENV MISE_DATA_DIR=/opt/mise MISE_CONFIG_DIR=/opt/mise/config MISE_STATE_DIR=/opt/mise/state MISE_CACHE_DIR=/home/rootless/.cache/mise \
    MISE_YES=1 MISE_ALL_COMPILE=false MISE_TRUSTED_CONFIG_PATHS=/workspace GOBIN=/opt/mise/gobin PATH=/opt/mise/shims:/opt/mise/gobin:$PATH
RUN mise use -g node@26.12.1 npm:pnpm@10.29.2 uv@0.12.1 python@3.14.2 && mise reshim \
 && node --version && pnpm --version && uv --version && python --version && rm -rf /home/rootless/.cache/mise
RUN npm i -g corepack@0.36.0 && mise reshim && corepack --version && rm -rf /home/rootless/.npm
# Outside mise, since a repository that pins another Node would hide a package of this one.
RUN npm i -g --prefix /opt/agent-browser agent-browser@0.45.0 && ln -s /opt/agent-browser/lib/node_modules/agent-browser/bin/agent-browser-linux-x64 /usr/local/bin/agent-browser \
 && mise reshim && cd /tmp && echo 'nodejs 24.22.1' >.tool-versions && agent-browser --version && rm -rf .tool-versions /home/rootless/.npm
RUN printf '\n[tool_alias]\npnpm = "npm:pnpm"\n\n[settings]\nexec_auto_install = false\nnot_found_auto_install = false\n' >> /opt/mise/config/config.toml && cat /opt/mise/config/config.toml
ARG GH_VERSION=2.106.0
ARG GH_SHA256=a476449fa9625413c54a3734eded62e9e480e49f421ff08e7f3b3879c059a033
RUN curl -fsSL -o /tmp/gh.tgz https://github.com/cli/cli/releases/download/v${GH_VERSION}/gh_${GH_VERSION}_linux_amd64.tar.gz \
 && echo "${GH_SHA256}  /tmp/gh.tgz" | sha256sum -c - && tar -xzf /tmp/gh.tgz -C /tmp \
 && install -m 755 /tmp/gh_${GH_VERSION}_linux_amd64/bin/gh /usr/local/bin/gh && rm -rf /tmp/gh.tgz /tmp/gh_${GH_VERSION}_linux_amd64 && gh --version \
 && docker compose version && docker buildx version && psql --version && ffmpeg -version | head -1 && chromium --version && chromium-headless-shell --version
USER root
COPY --from=idesk /out/idesk.deb /tmp/idesk.deb
RUN touch /tmp/stamp && apt-get update && apt-get install -y --no-install-recommends x11-utils x11-xserver-utils xdotool tint2 pcmanfm lxterminal mousepad \
      gpicview adwaita-icon-theme /tmp/idesk.deb hsetroot \
 && rm -rf /var/lib/apt/lists/* /tmp/idesk.deb && mkdir -p /usr/local/share/backgrounds \
 && ffmpeg -loglevel error -f lavfi -i "gradients=s=1920x1080:c0=0x1d2b3a:c1=0x3f6070:x0=0:y0=0:x1=1920:y1=1080:n=2" -frames:v 1 /usr/local/share/backgrounds/moor.png \
 && find /usr /etc /var /opt /home -xdev -cnewer /tmp/stamp -exec chown -h rootless:rootless {} + && rm /tmp/stamp
USER rootless
COPY --chown=rootless:rootless chromium-policy.json /etc/chromium/policies/managed/moor.json
COPY --chown=rootless:rootless chromium-flags /etc/chromium.d/moor
COPY --chown=rootless:rootless chromium-no-model.json /etc/chromium/no-on-device-model.json
COPY --chown=rootless:rootless openbox-rc.xml /etc/xdg/openbox/moor-apps.xml
COPY --chown=rootless:rootless desktop/tint2rc /etc/xdg/tint2/moor.tint2rc
COPY --chown=rootless:rootless desktop/applications/ /usr/local/share/applications/
COPY --chown=rootless:rootless desktop/home/ /home/rootless/
COPY --chown=rootless:rootless agent-browser.json /home/rootless/.agent-browser/config.json
COPY --chown=rootless:rootless --chmod=755 box-entry.sh box-ready moor-runc publish box phone screen desktop/box-desktop /usr/local/bin/
RUN perl -0pe 'BEGIN { local $/; open my $f, "<", "/etc/xdg/openbox/moor-apps.xml" or die; $apps = <$f> }' \
      -e 's#<number>4</number>#<number>1</number>#; s#<center>no</center>#<center>yes</center>#; s#<applications>.*</applications>\n#$apps#s' \
      /etc/xdg/openbox/rc.xml >/etc/xdg/openbox/moor-rc.xml && rm /etc/xdg/openbox/moor-apps.xml \
 && grep -q '<number>1</number>' /etc/xdg/openbox/moor-rc.xml && grep -q '<center>yes</center>' /etc/xdg/openbox/moor-rc.xml \
 && grep -q 'class="Emulator" type="utility"' /etc/xdg/openbox/moor-rc.xml \
 && mkdir -p /home/rootless/.idesktop && y=10 && lnk() { \
      i=$(find /usr/share/icons/hicolor/48x48 /usr/share/icons/hicolor/128x128 /usr/share/icons/Adwaita/scalable -name "$3.*" | head -1) && [ -n "$i" ] \
      && case $i in *.svg) mkdir -p /home/rootless/.local/share/idesk && ffmpeg -loglevel error -y -i "$i" -vf scale=48:48 /home/rootless/.local/share/idesk/$3.png \
         && i=/home/rootless/.local/share/idesk/$3.png ;; esac \
      && printf 'table Icon\n  Caption: %s\n  Command: %s\n  Icon: %s\n  Width: 48\n  Height: 48\n  X: 36\n  Y: %s\nend\n' "$1" "$2" "$i" $y >"/home/rootless/.idesktop/$1.lnk" \
      && y=$((y + 104)); } \
 && { echo 'workspace|pcmanfm /workspace|folder'; for f in /usr/local/share/applications/box-*.desktop; do \
      printf '%s|%s|%s\n' "$(sed -n 's/^Name=//p' $f)" "$(sed -n 's/^Exec=//p' $f)" "$(sed -n 's/^Icon=//p' $f)"; done | sort; } \
    | while IFS='|' read -r name cmd icon; do lnk "$name" "$cmd" "$icon"; done \
 && [ $(ls /home/rootless/.idesktop | wc -l) = 6 ]
RUN mv /usr/local/bin/runc /usr/local/libexec/runc-real && mv /usr/local/bin/moor-runc /usr/local/bin/runc && runc --version | head -1
ENV DOCKERD_ROOTLESS_ROOTLESSKIT_MTU=1280 DOCKERD_ROOTLESS_ROOTLESSKIT_FLAGS=--disable-host-loopback=false DOCKER_TLS_CERTDIR=/certs AGENT_BROWSER_NO_VERSION_CHECK=1
VOLUME /home/rootless/.local/share/docker
ENTRYPOINT ["/usr/local/bin/box-entry.sh"]
