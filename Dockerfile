ARG FFMPEG_IMAGE=ghcr.io/lurenyang418/biligo/ffmpeg:9.0.3-alpine3.25

FROM ${FFMPEG_IMAGE} AS ffmpeg

FROM --platform=$BUILDPLATFORM node:22-alpine AS web-build
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
ARG BILIGO_VERSION
ENV BILIGO_VERSION="${BILIGO_VERSION}"
RUN npm run check && npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS go-build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . ./
COPY --from=web-build /src/web/dist ./web/dist
ARG TARGETOS
ARG TARGETARCH
ARG BILIGO_VERSION
ARG BILIGO_IMAGE_BUILT_AT
RUN built_at="${BILIGO_IMAGE_BUILT_AT:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}" && \
    version_flag="" && \
    if [ -n "${BILIGO_VERSION}" ]; then version_flag="-X biligo/internal/server.appVersion=${BILIGO_VERSION}"; fi && \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags="-s -w -X biligo/internal/updates.builtAt=$built_at ${version_flag}" -o /out/biligo ./cmd/biligo

FROM alpine:3.25
ARG BILIGO_IMAGE_REPOSITORY
ARG BILIGO_RELEASE_CHANNEL=stable
ARG BILIGO_IMAGE_BUILT_AT
LABEL org.opencontainers.image.created="${BILIGO_IMAGE_BUILT_AT}"
RUN apk add --no-cache ca-certificates tzdata
COPY --from=ffmpeg /usr/local/bin/ffmpeg /usr/local/bin/ffprobe /usr/local/bin/
RUN ffmpeg -hide_banner -version >/dev/null && ffprobe -hide_banner -version >/dev/null
WORKDIR /app
COPY --from=go-build /out/biligo /usr/local/bin/biligo
RUN mkdir -p /data /media
ENV BILIGO_ADDR=0.0.0.0:2233 BILIGO_DATA_DIR=/data BILIGO_DB_PATH=/data/data.sqlite BILIGO_MEDIA_DIR=/media
ENV BILIGO_IMAGE_REPOSITORY="${BILIGO_IMAGE_REPOSITORY}" BILIGO_RELEASE_CHANNEL="${BILIGO_RELEASE_CHANNEL}"
EXPOSE 2233
VOLUME ["/data", "/media"]
ENTRYPOINT ["/usr/local/bin/biligo"]
