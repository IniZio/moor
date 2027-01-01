# The guest of a Box pod's VM: images/boxhost's dockerd with the kernel modules it needs, booted by images/vmhost.
ARG BOXHOST=moor-fresh-boxhost:dev
FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS kernel
ARG KERNEL=7.0.0-38-generic
ARG KERNEL_DEB=7.0.0-38.38
ARG IMAGE_SHA256=4679e22d19d480593b5b74d10f887787e9fac7c39dc8da723315d5d4b0e653a1
ARG MODULES_SHA256=ad2fed69c4430fea2d67f23bd672a4e68773049cf9984a63894f093879ec2ae0
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl zstd \
 && rm -rf /var/lib/apt/lists/* && cd /tmp \
 && curl -fsSL -o image.deb https://launchpad.net/ubuntu/+archive/primary/+files/linux-image-unsigned-${KERNEL}_${KERNEL_DEB}_amd64.deb \
 && echo "${IMAGE_SHA256}  image.deb" | sha256sum -c - \
 && curl -fsSL -o modules.deb https://launchpad.net/ubuntu/+archive/primary/+files/linux-modules-${KERNEL}_${KERNEL_DEB}_amd64.deb \
 && echo "${MODULES_SHA256}  modules.deb" | sha256sum -c - \
 && dpkg-deb -x image.deb x && dpkg-deb -x modules.deb x && rm image.deb modules.deb \
 && mkdir -p /out/boot && z=x/boot/vmlinuz-${KERNEL} \
 && for o in $(LC_ALL=C grep -aboP '\x28\xb5\x2f\xfd' $z | cut -d: -f1); do \
      tail -c +$((o + 1)) $z | zstd -dcq >/out/boot/vmlinux 2>/dev/null; \
      [ "$(head -c 4 /out/boot/vmlinux | od -An -tx1 | tr -d ' ')" = 7f454c46 ] && break; done \
 && [ "$(head -c 4 /out/boot/vmlinux | od -An -tx1 | tr -d ' ')" = 7f454c46 ] \
 && src=x/lib/modules/${KERNEL} && { [ -d $src ] || src=x/usr/lib/modules/${KERNEL}; } && dst=/out/lib/modules/${KERNEL} \
 && mkdir -p $dst && cp $src/modules.builtin* $src/modules.order $dst/ \
 && for d in net fs lib crypto arch kernel drivers/net; do mkdir -p $dst/kernel/$d && cp -a $src/kernel/$d/. $dst/kernel/$d/; done \
 && find $dst -name '*.zst' -exec zstd -dq --rm {} + && rm -rf x

FROM ${BOXHOST}
ARG KERNEL=7.0.0-38-generic
RUN apk add --no-cache kmod iproute2 socat e2fsprogs-extra
COPY --from=kernel /out/ /
COPY --chmod=755 moor-init /sbin/moor-init
RUN depmod ${KERNEL}
