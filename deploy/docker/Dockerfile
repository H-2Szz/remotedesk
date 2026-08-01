FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/remotedesk-server ./cmd/remotedesk-server

FROM alpine:3.22
RUN addgroup -S remotedesk && adduser -S -G remotedesk remotedesk
COPY --from=build /out/remotedesk-server /usr/local/bin/remotedesk-server
USER remotedesk
ENTRYPOINT ["/usr/local/bin/remotedesk-server"]
