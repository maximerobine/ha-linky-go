FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /ha-linky-go .

FROM scratch
LABEL org.opencontainers.image.source=https://github.com/maximerobine/ha-linky-go
LABEL org.opencontainers.image.description="Sync Home Assistant with Linky smart meters"
LABEL org.opencontainers.image.licenses=MIT
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /ha-linky-go /ha-linky-go
# Linky meters are in France. Without a timezone, data would be shifted to UTC.
ENV TZ=Europe/Paris
ENTRYPOINT ["/ha-linky-go"]
