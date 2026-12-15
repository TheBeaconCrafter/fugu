###
# Builder container
###
FROM --platform=$BUILDPLATFORM node:22-alpine AS node

WORKDIR /build
COPY client .

RUN rm -rf /build/*/node_modules/ && \
    rm -rf /build/*/dist/

RUN yarn install && \
    yarn build

FROM --platform=$BUILDPLATFORM tonistiigi/xx AS xx

FROM --platform=$BUILDPLATFORM golang:alpine AS builder

ARG TARGETPLATFORM
ARG BUILDPLATFORM

RUN apk add clang lld bash
COPY --from=xx / /

ARG tags
ARG version=devel
ARG sha=devel
ARG swagversion=1.16.4
ARG swagarch=x86_64

ENV CGO_ENABLED=1
ENV CGO_CFLAGS="-D_LARGEFILE64_SOURCE"

RUN mkdir /fugu && \
    wget https://github.com/swaggo/swag/releases/download/v${swagversion}/swag_${swagversion}_Linux_$swagarch.tar.gz && \
    mkdir -p ~/go/bin && \
    tar -zxvf swag*.tar.gz -C ~/go/bin && \
    rm -rf swag*.tar.gz

WORKDIR /build/pufferpanel

COPY go.mod go.sum ./
RUN xx-go mod download && xx-go mod verify

COPY . .

RUN ~/go/bin/swag init --pd --md . -o web/swagger -g web/loader.go

COPY --from=node /build/frontend/dist /build/pufferpanel/client/frontend/dist

ARG curseforgeKey=''

RUN xx-apk add musl-dev gcc
RUN xx-go build -buildvcs=false -tags "$tags" -ldflags "-X 'github.com/pufferpanel/pufferpanel/v3/config.curseforgeKey=$curseforgeKey' -X 'github.com/pufferpanel/pufferpanel/v3.Hash=$sha' -X 'github.com/pufferpanel/pufferpanel/v3.Version=$version'" -o /fugu/fugu github.com/pufferpanel/pufferpanel/v3/cmd
RUN if [[ "$BUILDPLATFORM" -eq "$TARGETPLATFORM" ]]; then go test ./...; fi
RUN xx-verify /fugu/fugu

###
# Generate final image
###

FROM alpine

ARG version=devel
ARG sha=devel

LABEL org.opencontainers.image.title="Fugu" \
      org.opencontainers.image.description="Fugu - game server management panel (personal fork of PufferPanel)" \
      org.opencontainers.image.source="https://github.com/TheBeaconCrafter/pufferpanel" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.version="$version" \
      org.opencontainers.image.revision="$sha"

EXPOSE 8080 5657
RUN mkdir -p /etc/pufferpanel && \
    mkdir -p /var/lib/pufferpanel /var/lib/pufferpanel/servers /var/lib/pufferpanel/binaries /var/lib/pufferpanel/cache && \
    mkdir -p /var/log/pufferpanel
    #addgroup --system -g 1000 pufferpanel && \
    #adduser -D -H --home /var/lib/pufferpanel --ingroup pufferpanel -u 1000 pufferpanel && \
    #chown -R pufferpanel:pufferpanel /etc/pufferpanel /var/lib/pufferpanel /var/log/pufferpanel

# Data paths intentionally stay at the upstream /etc/pufferpanel, /var/lib/pufferpanel and /var/log/pufferpanel
# locations so existing volume mounts keep working; fugu finds /etc/pufferpanel/config.json via its config fallback.
# The PUFFER_* variables below are kept on purpose: FUGU_* overrides PUFFER_*, so setting FUGU_* here would
# silently win over a user's `-e PUFFER_...`. Users may pass either prefix.
ENV GIN_MODE=release \
    PUFFER_PLATFORM="docker" \
    PUFFER_DOCKER_ROOT="" \
    PUFFER_DOCKER_DISALLOWHOST=true

#COPY --from=builder --chown=pufferpanel:pufferpanel --chmod=755 /pufferpanel /pufferpanel/bin
#COPY --from=builder --chown=pufferpanel:pufferpanel --chmod=755 /build/pufferpanel/entrypoint.sh /pufferpanel/bin/entrypoint.sh
#COPY --from=builder --chown=pufferpanel:pufferpanel --chmod=755 /build/pufferpanel/config.docker.json /etc/pufferpanel/config.json
COPY --from=builder --chmod=755 /fugu/fugu /pufferpanel/bin/fugu
# Compatibility: keep the upstream binary path working, and put fugu on PATH.
RUN ln -s fugu /pufferpanel/bin/pufferpanel && \
    ln -s /pufferpanel/bin/fugu /usr/local/bin/fugu
COPY --from=builder --chmod=755 /build/pufferpanel/entrypoint.sh /pufferpanel/bin/entrypoint.sh
COPY --from=builder --chmod=755 /build/pufferpanel/config.docker.json /etc/pufferpanel/config.json

VOLUME /etc/pufferpanel
VOLUME /var/lib/pufferpanel
VOLUME /var/log/pufferpanel

WORKDIR /var/lib/pufferpanel

#USER pufferpanel

# RUN /pufferpanel/bin/fugu db upgrade

ENTRYPOINT ["sh", "/pufferpanel/bin/entrypoint.sh"]