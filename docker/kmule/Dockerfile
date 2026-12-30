# KMule: built from this source tree, runs as one static binary.
#   docker compose -f docker/kmule/compose.yaml up -d --build
FROM golang:1.24 AS build
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOFLAGS=-buildvcs=false go build -trimpath -ldflags '-s -w' -o /kmule ./cmd/kmule \
 && mkdir -p /rootfs/data /rootfs/downloads /rootfs/tmp && chmod 1777 /rootfs/tmp

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /rootfs/ /
COPY --from=build /kmule /kmule
VOLUME ["/data", "/downloads"]
EXPOSE 4662/tcp 4672/udp 4711/tcp
STOPSIGNAL SIGTERM
ENTRYPOINT ["/kmule", "-data", "/data", "-listen", ":4711"]
