# syntax=docker/dockerfile:1
# Routine: one static binary on an empty base image.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
RUN apk add --no-cache ca-certificates
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH TARGETVARIANT
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/routine ./cmd/routine \
 && mkdir -p /out/data

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/routine /routine
COPY --from=build --chown=65532:65532 /out/data /data
USER 65532:65532
ENV ROUTINE_ADDR=:8080 ROUTINE_DATA_DIR=/data
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["/routine", "healthcheck"]
ENTRYPOINT ["/routine"]
CMD ["serve"]
LABEL org.opencontainers.image.title="Routine" \
      org.opencontainers.image.description="Dead simple routine planner that buzzes your smartwatch" \
      org.opencontainers.image.source="https://github.com/tborwi/routine" \
      org.opencontainers.image.licenses="MIT"
