FROM --platform=$BUILDPLATFORM node:24.15.0-alpine AS frontend
WORKDIR /src
ENV HUSKY=0
RUN corepack enable
COPY frontend/package.json frontend/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY frontend/ ./
RUN pnpm verify

FROM --platform=$BUILDPLATFORM golang:1.25.5-alpine3.23 AS builder
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
COPY --from=frontend /src/dist/ ./web/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /conflipt .

FROM alpine:3.23 AS runtime-base

FROM --platform=$BUILDPLATFORM alpine:3.23 AS runtime-packages
ARG TARGETARCH
COPY --from=runtime-base / /target/
RUN case "$TARGETARCH" in \
      amd64) apk_arch=x86_64 ;; \
      arm64) apk_arch=aarch64 ;; \
      *) exit 1 ;; \
    esac && \
    apk --root /target --arch "$apk_arch" --no-scripts --no-cache add arp-scan iproute2-minimal

FROM scratch
COPY --from=runtime-packages /target/ /
COPY --from=builder /conflipt /conflipt
EXPOSE 3000
ENTRYPOINT ["/conflipt"]
