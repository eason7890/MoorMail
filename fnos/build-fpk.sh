#!/usr/bin/env bash
# 打包飞牛 fnOS 应用包(.fpk)。
# 说明：fnOS 官方推荐用 fnpack 打包；此处用 tar 生成标准结构，
#      若你的 fnOS 版本要求 fnpack，请把 build/ 目录交给 fnpack pack 即可。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OUT="$ROOT/fnos/build"
VERSION="1.1.0"
ARCH="x86_64"

echo "[1/5] 清理并创建构建目录"
rm -rf "$OUT"
mkdir -p "$OUT/app" "$OUT/cmd"

echo "[2/5] 编译静态二进制 (linux/amd64)"
( cd "$ROOT" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
  go build -buildvcs=false -trimpath -ldflags "-s -w" -o "$OUT/app/moormail" . )

echo "[3/5] 生成图标"
python3 - "$OUT" <<'PY'
import struct, zlib, sys, os
out = sys.argv[1]
w = h = 256
raw = bytearray()
for y in range(h):
    raw.append(0)  # PNG filter type 0
    for x in range(w):
        r = 18
        g = max(90, 184 - int(60 * y / h))
        b = 134
        raw += bytes((r, g, b))

def chunk(t, d):
    return struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d) & 0xffffffff)

png = b"\x89PNG\r\n\x1a\n"
png += chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0))
png += chunk(b"IDAT", zlib.compress(bytes(raw), 9))
png += chunk(b"IEND", b"")
for name in ("ICON_256.PNG", "ICON.PNG"):
    open(os.path.join(out, name), "wb").write(png)
print("       图标已生成")
PY

echo "[4/5] 复制清单与生命周期脚本"
cp "$ROOT/fnos/manifest" "$OUT/manifest"
cp "$ROOT"/fnos/cmd/* "$OUT/cmd/"
chmod +x "$OUT"/cmd/*
mkdir -p "$OUT/app/data"

echo "[5/5] 打包 .fpk"
PKG="$ROOT/moormail_${VERSION}_${ARCH}.fpk"
tar -czf "$PKG" -C "$OUT" .
echo "完成：$PKG"
