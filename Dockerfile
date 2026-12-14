FROM node:24-alpine AS frontend
WORKDIR /build/web/admin
COPY web/admin/package*.json ./
RUN npm ci --no-audit --no-fund
COPY web/admin/ ./
COPY sdk/typescript/ /build/sdk/typescript/
RUN npm run build

FROM golang:1.27-alpine AS backend
WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY db/ db/
RUN CGO_ENABLED=0 go build -trimpath -o /out/api ./cmd/api && \
    CGO_ENABLED=0 go build -trimpath -o /out/worker ./cmd/worker && \
    CGO_ENABLED=0 go build -trimpath -o /out/migrate ./cmd/migrate && \
    CGO_ENABLED=0 go build -trimpath -o /out/seed ./cmd/seed

FROM alpine:3.23
RUN apk add --no-cache ca-certificates tzdata && addgroup -S hub && adduser -S -G hub hub
WORKDIR /app
COPY --from=backend /out/ /app/
COPY --from=frontend /build/web/admin/dist/ /app/web/admin/dist/
COPY api/ /app/api/
RUN mkdir /app/.cache && chown hub:hub /app/.cache
USER hub
ENV HTTP_ADDR=0.0.0.0:8080 WEB_DIR=/app/web/admin/dist TZ=Asia/Shanghai
EXPOSE 8080
CMD ["/app/api"]
