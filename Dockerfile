FROM golang:1.27.4-alpine3.24 AS build
RUN apk add --no-cache ca-certificates git build-base
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o /out/sngvy-intel ./cmd/sngvy-intel

FROM alpine:3.24
RUN apk add --no-cache ca-certificates tzdata sqlite-libs && addgroup -S app && adduser -S -G app app
WORKDIR /app
COPY --from=build /out/sngvy-intel /usr/local/bin/sngvy-intel
COPY config ./config
RUN mkdir -p /app/data /app/output /app/logs && chown -R app:app /app
USER app
ENTRYPOINT ["/usr/local/bin/sngvy-intel"]
CMD ["api"]
