# Guest portal: one static binary on an empty image. No shell, no package manager, no CA bundle (it only talks
# plain HTTP to n8n inside the cluster), no Slack code.
# Build context: images/guest-portal. The build stage runs on the build machine and cross-compiles, so the
# arm64 image needs no emulation.
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS src
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .

# `docker build --target test` is what CI runs before anything is published
FROM src AS test
RUN go vet ./... && go test -count=1 ./...

FROM src AS build
ARG TARGETOS TARGETARCH VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o /out/guest-portal .

FROM scratch
COPY --from=build /out/guest-portal /guest-portal
USER 65532:65532
EXPOSE 80 443
ENTRYPOINT ["/guest-portal"]
