# One Dockerfile for all three binaries; pick one with --build-arg APP.
#
#	docker build --build-arg APP=edge -t golang-proxy-edge .
#
# Stage 1 compiles a static binary. Stage 2 copies only that binary into
# an image with no shell and no package manager, running as non-root.

FROM golang:1.26-alpine AS build
WORKDIR /src

# Dependencies first: this layer is cached until go.mod or go.sum change,
# so editing code does not re-download modules.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG APP
RUN test -n "$APP" || (echo "set --build-arg APP=admin|edge|origin" && exit 1)
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/app ./cmd/${APP}

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/app /app
ENTRYPOINT ["/app"]
