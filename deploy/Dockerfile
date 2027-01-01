FROM golang:1.24-alpine AS builder
WORKDIR /src
COPY go.mod ./
COPY pkg ./pkg
COPY internal ./internal
COPY cmd ./cmd
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ow-master ./cmd/ow-master \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ow-announcer ./cmd/ow-announcer \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ow-sync ./cmd/ow-sync

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata && adduser -D -H owmaster
USER owmaster
WORKDIR /data
COPY --from=builder /out/ow-master /usr/local/bin/ow-master
COPY --from=builder /out/ow-announcer /usr/local/bin/ow-announcer
COPY --from=builder /out/ow-sync /usr/local/bin/ow-sync
EXPOSE 13739/tcp 13740/tcp 13741/udp
ENTRYPOINT ["/usr/local/bin/ow-master"]
CMD ["--listen", ":13739", "--data-dir", "/data"]
