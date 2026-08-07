# --- build stage ---
FROM golang:1.26-trixie AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -trimpath -ldflags="-s -w" -o /out/gigaset-directory .

# --- final stage ---
# Pure-Go SQLite driver (modernc.org/sqlite) means CGO_ENABLED=0 produces
# a fully static binary with no runtime library needs - distroless-static
# has no shell/package manager, smallest attack surface. Templates and
# static assets are go:embed'd into the binary, so this stage copies
# exactly one file.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/gigaset-directory /gigaset-directory
USER nonroot:nonroot
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD ["/gigaset-directory", "-healthcheck"]
ENTRYPOINT ["/gigaset-directory"]
