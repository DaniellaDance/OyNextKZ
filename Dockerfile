# syntax=docker/dockerfile:1
FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/oynext ./cmd/oynext
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/loadgen ./cmd/loadgen
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/eval ./cmd/eval

FROM alpine:3.20
RUN adduser -D -u 10001 oynext && mkdir -p /data && chown oynext:oynext /data
WORKDIR /app
COPY --from=build /out/oynext /out/loadgen /usr/local/bin/
USER oynext
ENV OYNEXT_DATA=/data/oynext.json
EXPOSE 8080
VOLUME ["/data"]
ENTRYPOINT ["oynext", "-addr", ":8080", "-data", "/data/oynext.json"]
