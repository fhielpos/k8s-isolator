# Build on the runner's native platform and cross-compile for the target one,
# so multi-arch builds don't need emulation.
FROM --platform=$BUILDPLATFORM golang:1.27 AS build

ARG TARGETOS
ARG TARGETARCH

WORKDIR /src

# Download dependencies first so they are cached when only the code changes
COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal

RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /isolator ./cmd/isolator

# Static binary, no shell or package manager, runs as non-root (65532)
FROM gcr.io/distroless/static:nonroot

COPY --from=build /isolator /isolator

# Numeric so kubelet can verify runAsNonRoot
USER 65532:65532

ENTRYPOINT ["/isolator"]
