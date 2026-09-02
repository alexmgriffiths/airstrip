# Runway control plane: Go API + built web UI in one image.
# syntax=docker/dockerfile:1.7

# --- UI ------------------------------------------------------------------
FROM node:24-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# --- API -----------------------------------------------------------------
FROM golang:1.26 AS api
WORKDIR /src
ENV CGO_ENABLED=0 GOOS=linux GOARCH=amd64
COPY api/go.mod api/go.sum ./
RUN go mod download
COPY api/ ./
RUN go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api

# --- runtime -------------------------------------------------------------
# Distroless: no shell, no package manager, non-root. The binary doubles as
# its own health check (`api -healthcheck`).
FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=api /out/api /app/api
COPY --from=web /web/dist /app/web
ENV PORT=8080 STATIC_DIR=/app/web
EXPOSE 8080
USER nonroot:nonroot
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s CMD ["/app/api", "-healthcheck"]
ENTRYPOINT ["/app/api"]
