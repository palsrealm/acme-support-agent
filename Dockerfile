# syntax=docker/dockerfile:1
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/acme-agent ./cmd/acme-agent

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/acme-agent /acme-agent
EXPOSE 8080
# Pass ANTHROPIC_API_KEY at run time to use Claude; without it the scripted model answers.
ENTRYPOINT ["/acme-agent", "-addr", "0.0.0.0:8080"]
