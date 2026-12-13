FROM golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS build
WORKDIR /src
COPY main.go .
RUN go mod init echo && CGO_ENABLED=0 go build -trimpath -ldflags=-s -o /echo .

FROM scratch
COPY --from=build /echo /echo
USER 65532:65532
ENTRYPOINT ["/echo"]
