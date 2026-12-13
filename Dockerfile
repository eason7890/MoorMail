# syntax=docker/dockerfile:1
# ---- 构建阶段 ----
ARG GO_VERSION=1.26
FROM golang:${GO_VERSION}-bookworm AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
ENV CGO_ENABLED=0 \
    GOPROXY=https://goproxy.cn,direct \
    GOSUMDB=sum.golang.google.cn
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/varmail .

# ---- 运行阶段（非 root） ----
FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S -g 10001 app \
    && adduser -S -G app -u 10001 app
WORKDIR /app
COPY --from=build /out/varmail /usr/local/bin/varmail
RUN mkdir -p /data && chown -R app:app /data
USER app
ENV MAILHUB_DATA=/data \
    MAILHUB_ADDR=:8080 \
    TZ=Asia/Shanghai
EXPOSE 8080
VOLUME ["/data"]
ENTRYPOINT ["/usr/local/bin/varmail"]
