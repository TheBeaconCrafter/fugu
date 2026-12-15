# Disposable machine image for the migration end-to-end test: the distribution with
# systemd as PID 1 (see run.sh for the docker run flags it needs), plus the tools the
# test itself uses. Nothing of PufferPanel or Fugu is baked in.
ARG BASE=debian:bookworm
FROM ${BASE}
ENV DEBIAN_FRONTEND=noninteractive container=docker
RUN apt-get update -qq \
 && apt-get install -y -qq --no-install-recommends \
      systemd systemd-sysv dbus ca-certificates curl jq sqlite3 procps xz-utils >/dev/null \
 && rm -rf /var/lib/apt/lists/*
RUN systemctl mask getty.target console-getty.service
STOPSIGNAL SIGRTMIN+3
CMD ["/lib/systemd/systemd"]
