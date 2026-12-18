# syntax=docker/dockerfile:1
# 离线构建：构建前确保 web/dist（make web-build）与 vendor/（go mod vendor）存在。
# 不执行任何 apk/npm/go 网络操作，镜像构建可在断网环境复现。
FROM golang:1.25-alpine AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -mod=vendor -trimpath -ldflags="-s -w" -o /out/superwork ./cmd/superwork \
 && CGO_ENABLED=0 GOOS=linux go build -mod=vendor -trimpath -ldflags="-s -w" -o /out/swlic ./cmd/swlic

FROM alpine:3.20
# 如需调用外部 HTTPS 模型服务，可在此处安装 ca-certificates（内网 HTTP 部署无需联网）
RUN adduser -D -u 10001 superwork && mkdir -p /data/sandbox /app/packs && chown -R superwork:superwork /data /app
WORKDIR /app
COPY --from=build /out/superwork /out/swlic /usr/local/bin/
COPY packs/ /app/packs/
USER 10001
EXPOSE 8080 9090
HEALTHCHECK --interval=15s --timeout=5s --retries=5 CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1
ENTRYPOINT ["superwork"]
