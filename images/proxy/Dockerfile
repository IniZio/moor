FROM alpine:3.22@sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f
RUN apk add --no-cache git git-daemon
COPY moor-proxy /usr/local/bin/moor-proxy
USER 65534
ENTRYPOINT ["/usr/local/bin/moor-proxy"]
