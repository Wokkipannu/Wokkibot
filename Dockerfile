FROM golang:1.27 AS build

WORKDIR /build

COPY go.mod go.sum ./

RUN go mod download

COPY . .

ARG GIT_COMMIT
RUN CGO_ENABLED=0 go build -ldflags="-X 'main.version=${GIT_COMMIT}' -w -s" -o bot main.go

FROM alpine:latest

COPY --from=build /build/bot /bin/bot

RUN apk --no-cache add ca-certificates curl ffmpeg tzdata deno

ENV TZ=Europe/Helsinki
RUN ln -snf /usr/share/zoneinfo/$TZ /etc/localtime && echo $TZ > /etc/timezone

RUN case "$(uname -m)" in \
        aarch64) YTDLP_ASSET=yt-dlp_musllinux_aarch64 ;; \
        x86_64) YTDLP_ASSET=yt-dlp_musllinux ;; \
        *) echo "Unsupported architecture for yt-dlp: $(uname -m)" && exit 1 ;; \
    esac \
    && curl -fL "https://github.com/yt-dlp/yt-dlp/releases/latest/download/${YTDLP_ASSET}" -o /usr/local/bin/yt-dlp \
    && chmod a+rx /usr/local/bin/yt-dlp

COPY --from=build /build/web/views /app/web/views

RUN chmod +x /bin/bot

EXPOSE 3000

CMD ["/bin/bot"]