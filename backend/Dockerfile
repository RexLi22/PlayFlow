FROM golang:1.27-alpine AS build
WORKDIR /src
ARG GOPROXY=https://goproxy.cn|https://proxy.golang.org,direct
ENV CGO_ENABLED=0
COPY backend/go.mod backend/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY backend/cmd ./cmd
COPY backend/internal ./internal
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -tags timetzdata -trimpath -ldflags="-s -w" -o /out/api ./cmd && \
    go build -tags timetzdata -trimpath -ldflags="-s -w" -o /out/worker ./cmd/worker

FROM alpine:3.23
WORKDIR /app
RUN adduser -D -H -s /sbin/nologin app && \
    mkdir -p .run/uploads && chown -R app:app .run
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/ ./
COPY backend/configs/config.docker.yaml ./configs/config.yaml
USER app
EXPOSE 8080
CMD ["/app/api"]
