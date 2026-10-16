# syntax=docker/dockerfile:1

# Polo in a container.
#
#   docker build -t polo -f docker/Dockerfile .
#   docker run -p 8888:8888 \
#     -v ./polo.yml:/etc/polo/polo.yml:ro \
#     -v polo-data:/var/lib/polo \
#     -v /var/run/docker.sock:/var/run/docker.sock \
#     polo
#
# Configuration files are read from /etc/polo; sessions and the database
# live in /var/lib/polo. The image ships git, ssh and the docker CLI, which is
# what most start commands use (mount the host socket to let them reach it).

FROM node:24.22.0-bookworm-slim AS client
WORKDIR /src
COPY package.json yarn.lock ./
COPY client/common/package.json client/common/
COPY client/manager/package.json client/manager/
COPY client/helper/package.json client/helper/
# Lifecycle scripts stay disabled: none is needed to build the client
RUN yarn install --frozen-lockfile --ignore-scripts --network-timeout 600000
COPY webpack.config.js ./
COPY client ./client
RUN mkdir -p pkg/services/static && yarn build:client:prod

FROM golang:1.27.2-bookworm AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY pkg ./pkg
COPY --from=client /src/pkg/services/static ./pkg/services/static
ARG TARGETOS=linux
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-s -w -X github.com/wufe/polo/pkg/storage.configurationFolder=/etc/polo" \
    -o /out/polo ./cmd/server

FROM docker:29.9.0-cli
LABEL org.opencontainers.image.title="Polo" \
      org.opencontainers.image.description="Git-based reverse proxy: every branch, tag or commit as a running preview" \
      org.opencontainers.image.source="https://github.com/wufe/polo" \
      org.opencontainers.image.licenses="MIT"
RUN apk add --no-cache git openssh-client ca-certificates tini
COPY --from=server /out/polo /usr/local/bin/polo
RUN mkdir -p /etc/polo /var/lib/polo
ENV POLO_CWD=/var/lib/polo
WORKDIR /var/lib/polo
VOLUME /var/lib/polo
EXPOSE 8888
# tini forwards SIGTERM to Polo (graceful shutdown) and reaps orphaned processes
ENTRYPOINT ["/sbin/tini", "--", "/usr/local/bin/polo"]
