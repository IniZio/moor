FROM docker:29-dind@sha256:2e5afaf0dca61bfd7da2939d4d446772b9fdcd2f9da0d18a4613d4a454dfb30c
RUN apk add --no-cache jq
COPY runc-rl /usr/local/bin/runc-rl
COPY boxhost-entry.sh /usr/local/bin/boxhost-entry.sh
VOLUME /var/lib/docker
ENTRYPOINT ["boxhost-entry.sh"]
