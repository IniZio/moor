FROM node:22@sha256:e13726ca604184d7a91fcacab1fc09eefd642dc28e79ac34e85540dd93b78cfb
ARG HERDR_CORE_VERSION=0.1.16
ARG HERDR_CORE_SHA256=58d6861176dc6fe905b58880d5bff07a9959be613a98e5d66b4583b04b6cfa45
RUN apt-get update && apt-get install -y --no-install-recommends openssh-client curl ripgrep tree jq file && rm -rf /var/lib/apt/lists/*
RUN curl -fsSL "https://releases.herdr.dev/core/${HERDR_CORE_VERSION}/herdr-core-linux-x86_64.tar.gz" -o /tmp/hc.tgz \
 && echo "${HERDR_CORE_SHA256}  /tmp/hc.tgz" | sha256sum -c - \
 && tar -xzf /tmp/hc.tgz -C /usr/local/bin herdr-core \
 && ln -s herdr-core /usr/local/bin/hc \
 && rm /tmp/hc.tgz \
 && herdr-core --version
ARG CLAUDE_CODE_VERSION=2.1.326
RUN npm install -g --no-fund --no-audit @anthropic-ai/claude-code@${CLAUDE_CODE_VERSION} && claude --version
ARG GROK_VERSION=2.0.6
ARG GROK_SHA256=1a2fff29072ddda23562d9482de62c34128e3d34a0275652eeb0391052de6933
RUN curl -fsSL "https://x.ai/cli/unified/agent-host-${GROK_VERSION}-linux-x86_64.gz" | gunzip > /usr/local/bin/agent-host \
 && echo "${GROK_SHA256}  /usr/local/bin/agent-host" | sha256sum -c - \
 && chmod 755 /usr/local/bin/agent-host && ln -s agent-host /usr/local/bin/grok
LABEL moor.harness=standin moor.harness.claude.version=${CLAUDE_CODE_VERSION} moor.harness.grok.version=${GROK_VERSION}
COPY bash-wrapper /tmp/bash-wrapper
COPY git-wrapper /usr/local/bin/git
COPY desk-entry.sh harness fetch-skills publish refused box box-ssh publish-relay ask ask-hook ask-typed propose /usr/local/bin/
COPY harness.d/ /usr/local/lib/harness/
COPY instructions.md /usr/local/share/harness/instructions.md
RUN chmod 755 /usr/local/bin/desk-entry.sh /usr/local/bin/harness /usr/local/bin/fetch-skills /usr/local/bin/publish /usr/local/bin/refused /usr/local/bin/box /usr/local/bin/box-ssh /usr/local/bin/publish-relay /usr/local/bin/ask /usr/local/bin/ask-hook /usr/local/bin/ask-typed /usr/local/bin/propose /usr/local/bin/git /usr/local/lib/harness/* \
 && mv /usr/bin/bash /usr/bin/bash.real && install -m 755 /tmp/bash-wrapper /usr/bin/bash && rm /tmp/bash-wrapper \
 && rm -f /var/log/lastlog /var/log/faillog && groupmod -g 2000000000 node && usermod -u 2000000000 node && chown -R node:node /home/node \
 && mkdir -p /workspace /desk /keys /share /skills && chown node /workspace /desk /keys /share /skills
ENV GIT_CONFIG_COUNT=2 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/dev/null \
    GIT_CONFIG_KEY_1=core.fsmonitor GIT_CONFIG_VALUE_1=false GIT_LFS_SKIP_SMUDGE=1
USER node
WORKDIR /workspace
ENTRYPOINT ["/usr/local/bin/desk-entry.sh"]
