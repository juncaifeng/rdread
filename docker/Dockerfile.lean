# syntax=docker/dockerfile:1
#
# 精简镜像：distroless，无 ffmpeg。
# 视频（v.redd.it）需要音视频合流时会降级为「存海报帧 + 原站链接」。
# 需要完整视频能力请用 Dockerfile.full。

ARG NODE_IMAGE=node:22-alpine
ARG GO_IMAGE=golang:1.26-alpine

FROM ${NODE_IMAGE} AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY go.* ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist

ARG VERSION=dev
ARG COMMIT=none
ARG DATE=unknown
RUN CGO_ENABLED=0 go build -tags embeddist -trimpath \
        -ldflags "-s -w \
          -X github.com/juncaifeng/rdread/internal/version.Version=${VERSION} \
          -X github.com/juncaifeng/rdread/internal/version.Commit=${COMMIT} \
          -X github.com/juncaifeng/rdread/internal/version.Date=${DATE}" \
        -o /out/rdread ./cmd/rdread \
    && mkdir -p /out/data \
    && chown 65532:65532 /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/rdread /usr/local/bin/rdread
COPY --from=build --chown=nonroot:nonroot /out/data /data
WORKDIR /data
EXPOSE 8787
ENTRYPOINT ["/usr/local/bin/rdread"]
CMD ["serve", "--addr", "0.0.0.0:8787", "--insecure-bind"]
