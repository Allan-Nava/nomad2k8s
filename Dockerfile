# Build the image from source: docker build -t nomad2k8s .
# The released image is Dockerfile.release; this one is for a checkout. Same contract: a static
# binary on distroless, no shell, non-root.
FROM golang:1.25 AS build
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/nomad2k8s ./cmd/nomad2k8s

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/nomad2k8s /nomad2k8s
ENTRYPOINT ["/nomad2k8s"]
CMD ["--help"]
