# KMule with VPN support: the same program on a small Debian base that has
# OpenVPN and nftables. Use docker/kmule instead when no VPN is wanted.
#   docker compose -f docker/kmule-vpn/compose.yaml up -d --build
FROM golang:1.24 AS build
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOFLAGS=-buildvcs=false go build -trimpath -ldflags '-s -w' -o /kmule ./cmd/kmule

FROM debian:13-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends openvpn nftables iproute2 ca-certificates util-linux \
 && rm -rf /var/lib/apt/lists/*
COPY --from=build /kmule /usr/local/bin/kmule
COPY docker/kmule-vpn/entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh
VOLUME ["/data", "/downloads"]
EXPOSE 4662/tcp 4672/udp 4711/tcp
STOPSIGNAL SIGTERM
ENTRYPOINT ["/entrypoint.sh"]
