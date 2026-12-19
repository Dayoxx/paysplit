# syntax=docker/dockerfile:1

# ---- build stage ----
FROM golang:alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/paysplit ./cmd/server

# ---- run stage ----
FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -u 10001 app
USER app
COPY --from=build /out/paysplit /paysplit
EXPOSE 8080
ENTRYPOINT ["/paysplit"]