# syntax=docker/dockerfile:1
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/...

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/api /api
COPY --from=build /out/seed /seed
COPY --from=build /out/simulate /simulate
COPY --from=build /out/promote /promote
COPY --from=build /out/worker /worker
COPY --from=build /out/daily /daily
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/api"]
