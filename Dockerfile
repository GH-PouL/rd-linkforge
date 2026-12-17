FROM golang:1.25-alpine AS builder

WORKDIR /src

COPY . .

RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /linkforged ./cmd/linkforged

FROM gcr.io/distroless/static:nonroot

COPY --from=builder /linkforged /linkforged

EXPOSE 7070 8080 6060

ENTRYPOINT ["/linkforged"]
