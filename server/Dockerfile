# 构建上下文是仓库根目录：docker build -f server/Dockerfile .
FROM --platform=$BUILDPLATFORM node:26.15.0-alpine AS frontend

RUN npm install -g pnpm@12.28.0

WORKDIR /src/server/frontend

COPY server/frontend/package.json server/frontend/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile

COPY server/frontend/ ./
RUN pnpm build

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS builder

ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev

ENV CGO_ENABLED=0

ARG GOPROXY=https://goproxy.cn,direct
ENV GOPROXY=${GOPROXY}

WORKDIR /src/server

COPY server/go.mod server/go.sum ./
RUN go mod download

COPY server/ ./
COPY --from=frontend /src/server/frontend/dist ./frontend/dist

RUN GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -ldflags="-w -s -X main.version=${VERSION}" -trimpath -o /out/sync-center-server .

FROM gcr.io/distroless/static-debian13

COPY --from=builder /out/sync-center-server /app.bin

VOLUME ["/data"]
EXPOSE 8080

ENTRYPOINT ["/app.bin"]
