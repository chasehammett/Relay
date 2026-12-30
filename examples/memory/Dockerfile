# relay memory in a container. Build from the repository root:
#   docker build -f examples/memory/Dockerfile -t relay-memory .
#   docker run -p 8787:8787 -v relay-memory:/data \
#     -e RELAY_MEMORY_PASSPHRASE='a long passphrase' \
#     -e RELAY_MEMORY_URL=https://memory.example.com relay-memory
FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /relay ./cmd/relay

FROM gcr.io/distroless/static-debian12
COPY --from=build /relay /relay
ENV RELAY_MEMORY_DIR=/data PORT=8787
VOLUME /data
EXPOSE 8787
ENTRYPOINT ["/relay", "memory", "serve"]
