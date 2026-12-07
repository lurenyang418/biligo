ARG ALPINE_VERSION=3.25
ARG FFMPEG_VERSION=9.0.3
ARG FFMPEG_SHA256=ca9648b3add91f598ae8fecdddc18d8e58adc210efff22fd14a3ed39664aa7da

FROM alpine:${ALPINE_VERSION} AS build
ARG FFMPEG_VERSION
ARG FFMPEG_SHA256

RUN apk add --no-cache \
	build-base \
	curl \
	nasm \
	pkgconf \
	tar \
	xz \
	zlib-dev \
	zlib-static

WORKDIR /src
RUN set -eu; \
	url="https://ffmpeg.org/releases/ffmpeg-${FFMPEG_VERSION}.tar.xz"; \
	curl -fsSL "$url" -o ffmpeg.tar.xz; \
	if [ -n "${FFMPEG_SHA256}" ]; then \
		echo "${FFMPEG_SHA256}  ffmpeg.tar.xz" | sha256sum -c -; \
	else \
		sha256sum ffmpeg.tar.xz; \
	fi; \
	tar -xJf ffmpeg.tar.xz --strip-components=1; \
	rm -f ffmpeg.tar.xz

# Tailored strictly to biligo's internal/media usage (fully static binaries):
# - Remux/merge/split/concat with stream copy (MP4/MOV/MKV/WebM/FLV/TS/M4S/raw)
# - Audio fallback transcode to AAC + aresample filter for concat timestamp repair
# - Cover embedding (JPEG/PNG/WebP -> MJPEG attached_pic)
# - Local file protocol only; zero network protocols, hwaccels, devices, or external codecs
RUN ./configure \
	--prefix=/usr/local \
	--pkg-config-flags="--static" \
	--extra-ldflags="-static" \
	--enable-static \
	--disable-shared \
	--enable-small \
	--disable-everything \
	--disable-doc \
	--disable-debug \
	--disable-network \
	--disable-autodetect \
	--disable-avdevice \
	--disable-ffplay \
	--enable-zlib \
	--enable-protocol=file \
	--enable-demuxer=mov,matroska,flv,aac,mp3,ogg,wav,flac,mpegts,avi,h264,hevc,image2,image_jpeg_pipe,image_png_pipe,image_webp_pipe,concat \
	--enable-muxer=mp4,mov,matroska,webm,segment \
	--enable-encoder=aac,mjpeg \
	--enable-decoder=mjpeg,png,webp,aac,aac_latm,ac3,eac3,flac,mp3,mp2,mp1,opus,vorbis,alac,nellymoser,adpcm_swf,pcm_s16le,pcm_s16be,pcm_s24le,pcm_s24be,pcm_s32le,pcm_s32be,pcm_u8,pcm_f32le,pcm_alaw,pcm_mulaw,h264,hevc,av1,mpeg4,vp8,vp9,flv,h263,vp6f,vp6a,subrip,ass,mov_text,webvtt \
	--enable-parser=h264,hevc,av1,mpeg4video,vp8,vp9,aac,aac_latm,ac3,flac,mpegaudio,opus,vorbis,mjpeg,png,webp \
	--enable-bsf=aac_adtstoasc,h264_mp4toannexb,hevc_mp4toannexb,extract_extradata,vp9_superframe,vp9_superframe_split,vp9_raw_reorder,av1_frame_merge,av1_frame_split,av1_metadata,h264_metadata,hevc_metadata,dts2pts,setts,null \
	--enable-filter=aresample,aformat,anull,abuffer,abuffersink,format,null,scale,buffer,buffersink,crop,transpose,vflip,hflip && \
	make -j"$(nproc)" && \
	make DESTDIR=/dist install && \
	rm -rf /dist/usr/local/include /dist/usr/local/lib /dist/usr/local/share && \
	strip --strip-all /dist/usr/local/bin/ffmpeg /dist/usr/local/bin/ffprobe && \
	test -x /dist/usr/local/bin/ffmpeg && \
	test -x /dist/usr/local/bin/ffprobe && \
	! readelf -l /dist/usr/local/bin/ffmpeg | grep -q INTERP && \
	! readelf -l /dist/usr/local/bin/ffprobe | grep -q INTERP && \
	! readelf -d /dist/usr/local/bin/ffmpeg | grep -q NEEDED && \
	! readelf -d /dist/usr/local/bin/ffprobe | grep -q NEEDED

FROM alpine:${ALPINE_VERSION} AS runtime
ARG FFMPEG_VERSION

LABEL org.opencontainers.image.title="biligo-ffmpeg" \
	org.opencontainers.image.description="Minimal static FFmpeg/FFprobe build tailored for biligo" \
	org.opencontainers.image.version="${FFMPEG_VERSION}"

COPY --from=build /dist/usr/local/bin/ffmpeg /dist/usr/local/bin/ffprobe /usr/local/bin/

# Verify all required components were actually enabled (configure silently ignores typos)
RUN set -eu; \
	ffmpeg -hide_banner -version; \
	ffprobe -hide_banner -version; \
	demuxers="$(ffmpeg -hide_banner -demuxers)"; \
	for name in mov matroska flv aac mp3 ogg wav flac mpegts avi h264 hevc image2 jpeg_pipe png_pipe webp_pipe concat; do \
		echo "$demuxers" | grep -Eq "[[:space:]]${name}([,[:space:]]|$)" || { echo "missing demuxer: $name" >&2; exit 1; }; \
	done; \
	muxers="$(ffmpeg -hide_banner -muxers)"; \
	for name in mp4 mov matroska webm segment; do \
		echo "$muxers" | grep -Eq "[[:space:]]${name}([,[:space:]]|$)" || { echo "missing muxer: $name" >&2; exit 1; }; \
	done; \
	encoders="$(ffmpeg -hide_banner -encoders)"; \
	for name in aac mjpeg; do \
		echo "$encoders" | grep -Eq "[[:space:]]${name}[[:space:]]" || { echo "missing encoder: $name" >&2; exit 1; }; \
	done; \
	filters="$(ffmpeg -hide_banner -filters)"; \
	for name in aresample scale format aformat; do \
		echo "$filters" | grep -Eq "[[:space:]]${name}[[:space:]]" || { echo "missing filter: $name" >&2; exit 1; }; \
	done; \
	protocols="$(ffmpeg -hide_banner -protocols)"; \
	echo "$protocols" | grep -Eq "[[:space:]]file$" || { echo "missing file protocol" >&2; exit 1; }; \
	! echo "$protocols" | grep -Eq "[[:space:]]https?$" || { echo "unexpected network protocol enabled" >&2; exit 1; }

ENTRYPOINT ["/usr/local/bin/ffmpeg"]
