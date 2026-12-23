# syntax=docker/dockerfile:1
FROM golang:1.24-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
COPY go.mod ./
COPY *.go ./
RUN go vet ./... && go test ./... && go build -trimpath -ldflags="-s -w" -o /out/tenant-app .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/tenant-app /tenant-app
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/tenant-app"]
