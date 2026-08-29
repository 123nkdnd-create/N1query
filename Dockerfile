FROM golang:1.27-alpine AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/wirego-proxy .

FROM alpine:3.22
RUN addgroup -S app && adduser -S -G app app
COPY --from=build /out/wirego-proxy /usr/local/bin/wirego-proxy
USER app
EXPOSE 5432
ENTRYPOINT ["/usr/local/bin/wirego-proxy"]
