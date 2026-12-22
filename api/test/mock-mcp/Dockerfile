FROM golang:1.25-alpine AS builder
WORKDIR /app
COPY go.mod ./
COPY *.go ./
RUN CGO_ENABLED=0 GOOS=linux go build -o /mock-mcp .

FROM alpine:3.21
COPY --from=builder /mock-mcp /mock-mcp
EXPOSE 9100
CMD ["/mock-mcp"]
