FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY main.go ./
RUN CGO_ENABLED=0 go build -trimpath -o /mxserver .

FROM alpine:3.20
WORKDIR /app
COPY --from=build /mxserver ./mxserver-bin
COPY bin/mihomo ./bin/mihomo
COPY ui ./ui
COPY profiles ./profiles
VOLUME ["/app/data", "/app/profiles"]
EXPOSE 8080 9090 7890 7891
ENTRYPOINT ["./mxserver-bin", "-mihomo", "./bin/mihomo"]
