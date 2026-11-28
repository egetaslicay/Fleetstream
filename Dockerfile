FROM node:22-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN mkdir -p ../internal/gateway/dist && npm run build

FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /internal/gateway/dist/app ./internal/gateway/dist/app
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /fleetstream ./cmd/fleetstream

FROM gcr.io/distroless/static:nonroot
COPY --from=build /fleetstream /fleetstream
ENTRYPOINT ["/fleetstream"]
