# syntax=docker/dockerfile:1.7
# ---------- Frontend ----------
FROM node:22-alpine AS webui
WORKDIR /src/webui
COPY webui/package.json webui/package-lock.json* ./
RUN npm install --no-audit --no-fund
COPY webui/ ./
RUN npm run build

# ---------- Backend ----------
FROM golang:1.23-alpine AS gobuild
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/wrongproxy ./cmd/wrongproxy

# ---------- Runtime ----------
FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=gobuild /out/wrongproxy /app/wrongproxy
COPY --from=webui /src/webui/dist /app/webui/dist
ENV HOME=/home/nonroot
EXPOSE 8000
VOLUME ["/home/nonroot/.wrongproxy"]
ENTRYPOINT ["/app/wrongproxy"]