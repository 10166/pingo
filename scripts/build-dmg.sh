#!/usr/bin/env zsh
set -euo pipefail

export COPYFILE_DISABLE=1

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT_DIR"

VERSION="${PINGO_VERSION:-1.1.3}"
DMG_VERSION="${PINGO_DMG_VERSION:-1.1.3}"
ARCH="${PINGO_ARCH:-arm64}"
OUT_DIR="$ROOT_DIR/dist"
APP_NAME="PinGo.app"
OUT_APP_DIR="$OUT_DIR/$APP_NAME"
DMG_PATH="$OUT_DIR/PinGo-v${DMG_VERSION}-${ARCH}.dmg"
SIGN_IDENTITY="${APPLE_SIGN_IDENTITY:--}"

STAGE_ROOT="$(mktemp -d)"
trap 'rm -rf "$STAGE_ROOT"' EXIT
APP_DIR="$STAGE_ROOT/$APP_NAME"
DMG_STAGING="$STAGE_ROOT/dmg-staging"
STAGE_DMG="$STAGE_ROOT/PinGo-v${DMG_VERSION}-${ARCH}.dmg"

mkdir -p "$OUT_DIR"
rm -rf "$OUT_APP_DIR" "$DMG_PATH"

echo "==> [1/4] Building PinGo binary (CGO_ENABLED=0, darwin/${ARCH}, mygo_noinspector)..."
CGO_ENABLED=0 GOOS=darwin GOARCH="$ARCH" go build \
  -trimpath \
  -tags mygo_noinspector \
  -ldflags="-s -w -X github.com/egoist/mygo.production=1 -X main.appVersion=${VERSION}" \
  -o "$OUT_DIR/pingo" \
  ./cmd/pingo

echo "==> [2/4] Assembling $APP_NAME bundle..."
mkdir -p "$APP_DIR/Contents/MacOS" "$APP_DIR/Contents/Resources"
cp -X "$OUT_DIR/pingo" "$APP_DIR/Contents/MacOS/pingo"
chmod +x "$APP_DIR/Contents/MacOS/pingo"

if [[ -f "$ROOT_DIR/assets/AppIcon.icns" ]]; then
  cp -X "$ROOT_DIR/assets/AppIcon.icns" "$APP_DIR/Contents/Resources/AppIcon.icns"
fi

cat > "$APP_DIR/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleDevelopmentRegion</key>
  <string>zh_CN</string>
  <key>CFBundleExecutable</key>
  <string>pingo</string>
  <key>CFBundleIconFile</key>
  <string>AppIcon</string>
  <key>CFBundleIdentifier</key>
  <string>dev.pingo.app</string>
  <key>CFBundleInfoDictionaryVersion</key>
  <string>6.0</string>
  <key>CFBundleName</key>
  <string>PinGo</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>CFBundleShortVersionString</key>
  <string>${VERSION}</string>
  <key>CFBundleVersion</key>
  <string>${VERSION}</string>
  <key>LSMinimumSystemVersion</key>
  <string>14.0</string>
  <key>LSUIElement</key>
  <true/>
  <key>NSHighResolutionCapable</key>
  <true/>
  <key>NSAccessibilityUsageDescription</key>
  <string>PinGo 需要辅助功能权限，用于在截图时自动识别窗口内的按钮、输入框和面板等 UI 控件边界。</string>
</dict>
</plist>
EOF

echo "==> [3/4] Signing $APP_NAME (identity: ${SIGN_IDENTITY})..."
xattr -cr "$APP_DIR" 2>/dev/null || true
if [[ "$SIGN_IDENTITY" == "-" ]]; then
  codesign -s - --deep --force "$APP_DIR"
else
  codesign --deep --force --options runtime --timestamp -s "$SIGN_IDENTITY" "$APP_DIR"
fi
codesign --verify --deep --strict "$APP_DIR"

echo "==> [4/4] Creating styled DMG at $DMG_PATH..."
mkdir -p "$DMG_STAGING/.background"
cp -R "$APP_DIR" "$DMG_STAGING/"
ln -s /Applications "$DMG_STAGING/Applications"

if [[ -f "$ROOT_DIR/assets/dmg-bg.png" ]]; then
  cp -X "$ROOT_DIR/assets/dmg-bg.png" "$DMG_STAGING/.background/dmg-bg.png"
fi
if [[ -f "$ROOT_DIR/assets/AppIcon.icns" ]]; then
  cp -X "$ROOT_DIR/assets/AppIcon.icns" "$DMG_STAGING/.VolumeIcon.icns"
fi

RW_DMG="$STAGE_ROOT/PinGo-rw.dmg"
hdiutil create \
  -volname "PinGo" \
  -srcfolder "$DMG_STAGING" \
  -ov \
  -format UDRW \
  -fs HFS+ \
  -size 64m \
  "$RW_DMG" >/dev/null

MOUNT_POINT=""
ATTACH_OUT="$(hdiutil attach -readwrite -noverify -noautoopen "$RW_DMG")"
MOUNT_POINT="$(echo "$ATTACH_OUT" | awk -F'\t' '/\/Volumes\// {print $NF; exit}')"

if [[ -n "$MOUNT_POINT" && -d "$MOUNT_POINT" ]]; then
  VOL_NAME="$(basename "$MOUNT_POINT")"
  if command -v SetFile >/dev/null 2>&1 && [[ -f "$MOUNT_POINT/.VolumeIcon.icns" ]]; then
    SetFile -a C "$MOUNT_POINT" 2>/dev/null || true
  fi
  if [[ -f "$MOUNT_POINT/.background/dmg-bg.png" ]]; then
    chflags hidden "$MOUNT_POINT/.background" 2>/dev/null || true
    CGO_ENABLED=0 go run "$ROOT_DIR/scripts/dmg_dsstore.go" "$MOUNT_POINT" ".background/dmg-bg.png" "$VOL_NAME"
  fi
  sync
  hdiutil detach "$MOUNT_POINT" -quiet || hdiutil detach "$MOUNT_POINT" -force
fi

hdiutil convert "$RW_DMG" \
  -format UDZO \
  -imagekey zlib-level=9 \
  -ov \
  -o "$STAGE_DMG" >/dev/null

cp -X "$STAGE_DMG" "$DMG_PATH"
cp -R "$APP_DIR" "$OUT_APP_DIR"
find "$OUT_APP_DIR" -name '._*' -delete 2>/dev/null || true

if [[ "$SIGN_IDENTITY" != "-" && -n "${APPLE_NOTARY_PROFILE:-}" ]]; then
  echo "==> Submitting DMG for Apple Notarization..."
  xcrun notarytool submit "$DMG_PATH" --keychain-profile "$APPLE_NOTARY_PROFILE" --wait
  xcrun stapler staple "$DMG_PATH"
fi

ls -lh "$DMG_PATH"
