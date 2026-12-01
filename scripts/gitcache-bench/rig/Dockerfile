FROM alpine:3.22
RUN apk add --no-cache git git-daemon nginx fcgiwrap spawn-fcgi
RUN git config --system uploadpack.allowFilter true && git config --system uploadpack.allowAnySHA1InWant true && git config --system protocol.version 2 && git config --system --add safe.directory '*'
COPY nginx.conf /etc/nginx/nginx.conf
CMD ["sh", "-c", "spawn-fcgi -s /run/fcgi.sock -u nginx -U nginx -- /usr/bin/fcgiwrap && nginx -g 'daemon off;'"]
