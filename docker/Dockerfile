# KMule engine trial: aMule and MyMule in one container, built by the same
# installer that is used on Proxmox LXC and on servers.
FROM debian:13-slim
COPY trial/ /usr/src/kmule-trial/
RUN /usr/src/kmule-trial/install.sh --binaries-only && rm -rf /var/lib/apt/lists/*
VOLUME ["/var/lib/kmule-trial", "/srv/kmule-trial"]
EXPOSE 4662/tcp 4665/udp 4672/udp 4762/tcp 4772/udp 4711/tcp 4721/tcp
STOPSIGNAL SIGTERM
ENTRYPOINT ["/opt/kmule-trial/run-all.sh"]
