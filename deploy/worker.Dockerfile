# Yumme worker（yumme-worker）多阶段容器镜像。
# 适用场景：需要容器化调度或挂载宿主机 BuildKit socket 运行的任务内核；
# 标准 Linux 宿主机节点仍推荐使用 deploy/systemd/yumme-worker.service.example。
ARG GO_IMAGE=golang:1.27-alpine
ARG RUNTIME_IMAGE=alpine:3.21

FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY gen ./gen
COPY internal ./internal

ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_TIME=unknown

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath \
    -ldflags="-s -w -X 'github.com/sunshanpeng/yumme/internal/lib/buildinfo.Version=${VERSION}' -X 'github.com/sunshanpeng/yumme/internal/lib/buildinfo.Commit=${COMMIT}' -X 'github.com/sunshanpeng/yumme/internal/lib/buildinfo.BuildTime=${BUILD_TIME}'" \
    -o /out/yumme-worker ./cmd/yumme-worker

FROM ${RUNTIME_IMAGE}
RUN apk add --no-cache ca-certificates tzdata \
 && addgroup -S -g 10001 yumme \
 && adduser -S -D -H -u 10001 -G yumme yumme
COPY --from=build /out/yumme-worker /usr/local/bin/yumme-worker
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/yumme-worker"]
CMD ["run"]
