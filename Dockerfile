FROM golang:1.26-alpine AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=bind,source=.,target=/context GOPROXY=file:///context/.tmp/build-cache,https://proxy.golang.org,direct go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go test ./... && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /gateway ./cmd/app

FROM node:24-alpine AS frontend
WORKDIR /src
COPY frontend/package*.json ./
RUN npm ci --no-audit --no-fund
COPY frontend/ ./
RUN npm run check && npm run build

FROM node:24-alpine AS codex
WORKDIR /cli
RUN npm install --ignore-scripts --no-audit --no-fund @openai/codex@0.179.0 \
    && cp "$(find node_modules -type f -path '*/bin/codex' -print -quit)" /codex \
    && /codex --version

FROM alpine:3.23
COPY --from=codex /codex /usr/local/bin/codex
COPY --from=backend /gateway /usr/local/bin/camarades
COPY --from=frontend /src/dist /ui
COPY LICENSE NOTICE LICENSE.codex NOTICE.codex /usr/share/doc/camarades/
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/camarades"]
