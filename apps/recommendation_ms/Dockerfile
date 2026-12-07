FROM golang:tip-alpine3.24 AS build

WORKDIR /

COPY gen/ gen/
COPY apps/recommendation_ms/go.mod apps/recommendation_ms/go.sum apps/recommendation_ms/

WORKDIR /apps/recommendation_ms
RUN go mod download

COPY apps/recommendation_ms/ ./

RUN CGO_ENABLED=0 GOOS=linux go build -o main ./cmd/main.go

FROM gcr.io/distroless/base-debian12:nonroot

WORKDIR /

COPY --from=build /apps/recommendation_ms/main .

EXPOSE 50052

USER nonroot:nonroot

ENTRYPOINT [ "./main" ]
