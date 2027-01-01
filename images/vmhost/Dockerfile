ARG BOXVM=moor-fresh-boxvm:dev
FROM ${BOXVM} AS guest

FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS rootfs
RUN apt-get update && apt-get install -y --no-install-recommends e2fsprogs zstd && rm -rf /var/lib/apt/lists/*
COPY --from=guest / /rootfs/
RUN mv /rootfs/boot/vmlinux /vmlinux \
 && truncate -s $(( $(du -sm /rootfs | cut -f1) * 12 / 10 + 512 ))M /rootfs.ext4 \
 && mkfs.ext4 -q -F -d /rootfs /rootfs.ext4 && rm -rf /rootfs \
 && zstd -q -T0 --rm /rootfs.ext4 -o /rootfs.ext4.zst

FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0
ARG CH_VERSION=v53.0
ARG CH_SHA256=448af3d4e59b22c2987f7df94c213ad40fb53a10d437e42b5ee6c4fce7c29ecc
ARG DOCKER_VERSION=29.10.2
ARG DOCKER_SHA256=6813af07af22b513006ef8c5a06ce9de8e19342274fdd300999ebd11ef5501d9
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl iproute2 iptables zstd \
 && rm -rf /var/lib/apt/lists/* \
 && curl -fsSL -o /usr/local/bin/cloud-hypervisor https://github.com/cloud-hypervisor/cloud-hypervisor/releases/download/${CH_VERSION}/cloud-hypervisor-static \
 && echo "${CH_SHA256}  /usr/local/bin/cloud-hypervisor" | sha256sum -c - && chmod 755 /usr/local/bin/cloud-hypervisor \
 && curl -fsSL -o /tmp/docker.tgz https://download.docker.com/linux/static/stable/x86_64/docker-${DOCKER_VERSION}.tgz \
 && echo "${DOCKER_SHA256}  /tmp/docker.tgz" | sha256sum -c - \
 && tar -xzf /tmp/docker.tgz -C /usr/local/bin --strip-components=1 docker/docker && rm /tmp/docker.tgz \
 && cloud-hypervisor --version && docker --version
COPY --from=rootfs /vmlinux /rootfs.ext4.zst /opt/boxvm/
COPY --chmod=755 moor-vmhost /usr/local/bin/moor-vmhost
ENTRYPOINT ["moor-vmhost"]
