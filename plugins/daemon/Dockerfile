# syntax=docker/dockerfile:1
# 插件守护进程镜像：用 swpack 将两个官方插件打成签名安装包（.swpkg）内置，负责上传安装、验签、解包、进程生命周期与路由。
FROM golang:1.25-alpine AS build
ARG PLUGIN_SIGNING_KEY
WORKDIR /src
COPY . .
RUN set -eux; \
    mkdir -p /out/bundled /out/pkgs/contract-review/bin /out/pkgs/contract-review/ui /out/pkgs/bidding/bin /out/pkgs/bidding/ui; \
    CGO_ENABLED=0 GOOS=linux go build -mod=vendor -trimpath -ldflags="-s -w" -o /out/plugin-daemon ./cmd/plugin-daemon; \
    CGO_ENABLED=0 GOOS=linux go build -mod=vendor -trimpath -ldflags="-s -w" -o /out/swpack ./cmd/swpack; \
    CGO_ENABLED=0 GOOS=linux go build -mod=vendor -trimpath -ldflags="-s -w" -o /out/pkgs/contract-review/bin/plugin ./cmd/plugin-contract-review; \
    CGO_ENABLED=0 GOOS=linux go build -mod=vendor -trimpath -ldflags="-s -w" -o /out/pkgs/bidding/bin/plugin ./cmd/plugin-bidding; \
    cp -r plugins/shared/ui/. /out/pkgs/contract-review/ui/; \
    cp -r plugins/contract-review/ui/. /out/pkgs/contract-review/ui/; \
    cp -r plugins/shared/ui/. /out/pkgs/bidding/ui/; \
    cp -r plugins/bidding/ui/. /out/pkgs/bidding/ui/; \
    cp plugins/contract-review/plugin.yaml /out/pkgs/contract-review/plugin.yaml; \
    cp plugins/bidding/plugin.yaml /out/pkgs/bidding/plugin.yaml; \
    test -n "$PLUGIN_SIGNING_KEY" || { echo "PLUGIN_SIGNING_KEY build arg is required (generate with: go run ./cmd/swpack keygen)"; exit 1; }; \
    /out/swpack pack --dir /out/pkgs/contract-review --key "$PLUGIN_SIGNING_KEY" --out /out/bundled/contract-review-1.0.0.swpkg; \
    /out/swpack pack --dir /out/pkgs/bidding --key "$PLUGIN_SIGNING_KEY" --out /out/bundled/bidding-1.0.0.swpkg; \
    ls -lh /out/bundled

FROM alpine:3.20
RUN adduser -D -u 10003 swplugin && mkdir -p /app/bundled /data && chown -R swplugin:swplugin /data /app
WORKDIR /app
COPY --from=build /out/plugin-daemon /usr/local/bin/plugin-daemon
COPY --from=build /out/bundled /app/bundled
USER swplugin
ENV PLUGIN_DAEMON_PORT=8300 PLUGIN_DATA_DIR=/data PLUGIN_BUNDLED_DIR=/app/bundled
EXPOSE 8300
VOLUME ["/data"]
HEALTHCHECK --interval=15s --timeout=5s --retries=5 CMD wget -qO- http://127.0.0.1:8300/healthz >/dev/null || exit 1
ENTRYPOINT ["plugin-daemon"]
