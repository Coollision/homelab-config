# Slack bridge: one static binary plus the CA bundle (it talks TLS to Slack) on an empty image.
# Build context: images/slack-bridge. The build stage runs on the build machine and cross-compiles, so the
# arm64 image needs no emulation.
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS src
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY . .

# `docker build --target test` is what CI runs before anything is published
FROM src AS test
RUN go vet ./... && go test -count=1 ./...

FROM src AS build
ARG TARGETOS TARGETARCH VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o /out/slack-bridge .

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/slack-bridge /slack-bridge
USER 65532:65532
ENTRYPOINT ["/slack-bridge"]
