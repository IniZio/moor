FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0
ARG DOCKER_VERSION=29.10.2
ARG DOCKER_SHA256=6813af07af22b513006ef8c5a06ce9de8e19342274fdd300999ebd11ef5501d9
ARG KUBECTL_VERSION=v1.35.12
ARG KUBECTL_SHA256=8f92535a14b567adbda5b48f8192105ad42f53027d9b5f9edb869451809917e6
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl git openssh-client \
 && rm -rf /var/lib/apt/lists/* \
 && curl -fsSL -o /tmp/docker.tgz https://download.docker.com/linux/static/stable/x86_64/docker-${DOCKER_VERSION}.tgz \
 && echo "${DOCKER_SHA256}  /tmp/docker.tgz" | sha256sum -c - \
 && tar -xzf /tmp/docker.tgz -C /usr/local/bin --strip-components=1 docker/docker && rm /tmp/docker.tgz \
 && curl -fsSL -o /usr/local/bin/kubectl https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/amd64/kubectl \
 && echo "${KUBECTL_SHA256}  /usr/local/bin/kubectl" | sha256sum -c - && chmod 755 /usr/local/bin/kubectl \
 && docker --version && kubectl version --client \
 && groupadd -g 1000 runner && useradd -l -m -u 1000 -g runner -s /bin/bash -p '*' runner \
 && mkdir -p /var/lib/moor-runner && chown runner:runner /var/lib/moor-runner
COPY --chmod=755 moor-runner /usr/local/bin/moor-runner
USER runner
ENTRYPOINT ["moor-runner"]
