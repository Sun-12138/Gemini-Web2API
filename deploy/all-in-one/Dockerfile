FROM debian:bookworm-slim

RUN set -eux; \
    if [ -f /etc/apt/sources.list.d/debian.sources ]; then \
        sed -i 's|deb.debian.org|mirrors.aliyun.com|g' /etc/apt/sources.list.d/debian.sources; \
    fi; \
    if [ -f /etc/apt/sources.list ]; then \
        sed -i 's|deb.debian.org|mirrors.aliyun.com|g' /etc/apt/sources.list; \
    fi; \
    apt-get update; \
    apt-get install -y --no-install-recommends \
        ca-certificates tzdata \
        libgtk-3-0 libasound2 libnss3 libdbus-glib-1-2 libxtst6 libxrandr2 libgbm1 libxkbcommon0 \
        libpango-1.0-0 libcairo2 libxcomposite1 libxdamage1 libxfixes3 libx11-xcb1 \
        libgl1-mesa-dri libglx-mesa0 \
        xvfb x11vnc novnc websockify fluxbox xclip; \
    rm -rf /var/lib/apt/lists/*

COPY gemini-web2api /usr/local/bin/gemini-web2api
COPY entrypoint.sh /opt/entrypoint.sh
RUN chmod +x /opt/entrypoint.sh /usr/local/bin/gemini-web2api

ENV TZ=Asia/Shanghai \
    DISPLAY=:99 \
    LIBGL_ALWAYS_SOFTWARE=1 \
    __GLX_VENDOR_LIBRARY_NAME=mesa \
    LISTEN_ADDR=0.0.0.0:8007

EXPOSE 8007 6080

ENTRYPOINT ["/opt/entrypoint.sh"]
