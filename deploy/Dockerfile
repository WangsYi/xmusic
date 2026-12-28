# Stage 1: Build React PWA frontend
FROM node:22-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json* ./
RUN npm install
COPY web/ ./
RUN npm run build

# Stage 2: Build pure-Go zero-CGO single binary with embedded web/dist
FROM golang:1.26-alpine AS go-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web-builder /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/xmusic ./cmd/xmusic

# Stage 3: Minimal NAS runtime image with ffmpeg
FROM alpine:3.21
RUN apk add --no-cache ffmpeg ca-certificates tzdata
COPY --from=go-builder /out/xmusic /usr/local/bin/xmusic
VOLUME ["/data", "/cache", "/archive"]
ENV XMUSIC_ADDR=":8080" \
    XMUSIC_DATA_DIR="/data" \
    XMUSIC_CACHE_DIR="/cache" \
    XMUSIC_ARCHIVE_DIR="/archive" \
    XMUSIC_CACHE_POLICY="cache_on_play" \
    XMUSIC_CACHE_MAX_MB="20480"
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/xmusic"]
