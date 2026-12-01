FROM node:26-alpine AS client

WORKDIR /app/client

COPY client/package.json client/package-lock.json ./

RUN npm ci

COPY client ./

RUN npm run build

FROM golang:1.26-alpine AS build

WORKDIR /src

COPY go.mod go.sum ./

RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY cmd ./cmd
COPY internal ./internal
COPY migrations ./migrations

RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/...

FROM alpine:3

RUN adduser -D -u 10001 app

WORKDIR /app

COPY --from=build /out/ ./
COPY --from=client /app/client/dist ./client/dist

USER app

ENV PORT=8080

EXPOSE 8080

CMD ["sh", "-c", "./migrate && exec ./server"]
