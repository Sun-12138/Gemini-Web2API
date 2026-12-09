#!/bin/bash
set -euo pipefail

DISPLAY_NUM=99
SCREEN_W=${SCREEN_W:-1280}
SCREEN_H=${SCREEN_H:-900}

echo "[entrypoint] ============================================"
echo "[entrypoint] Gemini-Web2API 一体化容器"
echo "[entrypoint]   API/管理端 :8007"
echo "[entrypoint]   浏览器画面 :6080 (noVNC)"
echo "[entrypoint] ============================================"

# ---------- 虚拟显示（浏览器登录时用；常驻开销很小）----------
mkdir -p /data/browser
if command -v Xvfb >/dev/null 2>&1; then
    # docker restart 会保留容器文件系统，残留的锁会让新 Xvfb 认为已有实例而退出
    rm -f "/tmp/.X${DISPLAY_NUM}-lock" "/tmp/.X11-unix/X${DISPLAY_NUM}" 2>/dev/null
    echo "[entrypoint] 启动 Xvfb :${DISPLAY_NUM} ${SCREEN_W}x${SCREEN_H}"
    Xvfb ":${DISPLAY_NUM}" -screen 0 "${SCREEN_W}x${SCREEN_H}x24" -ac +extension GLX +render -noreset >/tmp/xvfb.log 2>&1 &
    export DISPLAY=":${DISPLAY_NUM}"
    for i in $(seq 1 20); do
        [ -e "/tmp/.X11-unix/X${DISPLAY_NUM}" ] && break
        sleep 0.5
    done
    if command -v fluxbox >/dev/null 2>&1; then
        fluxbox >/tmp/fluxbox.log 2>&1 &
        sleep 1
    fi
    if command -v x11vnc >/dev/null 2>&1; then
        echo "[entrypoint] 启动 x11vnc :5900"
        x11vnc -display ":${DISPLAY_NUM}" -forever -shared -nopw -rfbport 5900 -quiet -noxdamage >/tmp/x11vnc.log 2>&1 &
        sleep 1
    fi
    if command -v websockify >/dev/null 2>&1 && [ -d /usr/share/novnc ]; then
        echo "[entrypoint] 启动 noVNC :6080"
        websockify --web=/usr/share/novnc 6080 localhost:5900 >/tmp/novnc.log 2>&1 &
        sleep 1
    fi
else
    echo "[entrypoint] 未安装 Xvfb，浏览器登录功能不可用（API 仍正常）"
fi

# ---------- Gemini 主进程 ----------
echo "[entrypoint] 启动 Gemini-Web2API"
exec /usr/local/bin/gemini-web2api --open-ui=false
