FROM golang:1.26-alpine AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=bind,source=build-cache,target=/cache GOPROXY=file:///cache,https://proxy.golang.org,direct go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go test ./... && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /gateway ./cmd/app

FROM node:24-alpine AS frontend
WORKDIR /src
COPY frontend/package*.json ./
RUN npm ci --no-audit --no-fund
COPY frontend/ ./
RUN npm run check && npm run build

FROM alpine:3.23
COPY --from=backend /gateway /usr/local/bin/camarades
COPY --from=frontend /src/dist /ui
COPY LICENSE NOTICE /usr/share/doc/camarades/
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/camarades"]
