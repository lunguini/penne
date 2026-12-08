# syntax=docker/dockerfile:1
FROM golang:1.23-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOOS=linux
COPY --chmod=644 go.mod go.sum ./
RUN go build -o /bin/app ./cmd/app

FROM alpine:3.20
LABEL org.opencontainers.image.source="https://example.com/repo"
ARG VERSION=dev
COPY --from=build /bin/app /usr/local/bin/app
EXPOSE 8080/tcp
USER app
ENTRYPOINT ["/usr/local/bin/app"]
CMD ["--help"]
