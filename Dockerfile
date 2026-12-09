FROM --platform=$BUILDPLATFORM golang:1.27.5-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w -X main.version=$VERSION" -o /blocktsa .
RUN mkdir -p /state && chown 65532:65532 /state
FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build --chown=65532:65532 /state /data
COPY --from=build /blocktsa /blocktsa
COPY licenses /licenses
COPY LICENSE /licenses/BlockTSA
USER 65532:65532
WORKDIR /data
ENV BLOCKTSA_DB=/data/blocktsa.db BLOCKTSA_WALLET=/data/keystore BLOCKTSA_LISTEN=0.0.0.0:8080
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=4s CMD ["/blocktsa","healthcheck"]
ENTRYPOINT ["/blocktsa"]
CMD ["serve"]
