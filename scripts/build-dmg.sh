#!/usr/bin/env zsh
set -euo pipefail

export COPYFILE_DISABLE=1

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT_DIR"

VERSION="${PINGO_VERSION:-$(plutil -extract version raw mygo.json)}"
DMG_VERSION="${PINGO_DMG_VERSION:-$VERSION}"
ARCH="${PINGO_ARCH:-arm64}"
OUT_DIR="$ROOT_DIR/dist"
APP_NAME="PinGo.app"
OUT_APP_DIR="$OUT_DIR/$APP_NAME"
DMG_PATH="$OUT_DIR/PinGo-v${DMG_VERSION}-${ARCH}.dmg"
SIGN_IDENTITY="${APPLE_SIGN_IDENTITY:--}"

STAGE_ROOT="$(mktemp -d)"
trap 'rm -rf "$STAGE_ROOT"' EXIT
TARGET="darwin-$ARCH"
BUILD_DIR="$STAGE_ROOT/$TARGET"
APP_DIR="$BUILD_DIR/$APP_NAME"
DMG_STAGING="$STAGE_ROOT/dmg-staging"
STAGE_DMG="$STAGE_ROOT/PinGo-v${DMG_VERSION}-${ARCH}.dmg"

mkdir -p "$OUT_DIR"
rm -rf "$OUT_APP_DIR" "$DMG_PATH"

# The DMG and the signed update must contain the very same app bundle.
# MyGo embeds the update public key, feed and startup rollback support.
echo "==> Building PinGo $VERSION ($TARGET)..."
CGO_ENABLED=0 go tool mygo build -platform "darwin/$ARCH" -version "$VERSION" \
  -sign "$SIGN_IDENTITY" -skip-dmg -o "$STAGE_ROOT"
codesign --verify --deep --strict "$APP_DIR"

cp -X "$APP_DIR/Contents/MacOS/PinGo" "$OUT_DIR/pingo"

echo "==> Creating styled DMG at $DMG_PATH..."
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

if [[ -n "${MYGO_UPDATER_PRIVATE_KEY:-}" ]]; then
  mkdir -p "$OUT_DIR/$TARGET"
  cp -X "$BUILD_DIR/pingo-$VERSION-$TARGET.tar.gz" "$BUILD_DIR/update-$TARGET.json" "$OUT_DIR/$TARGET/"
else
  echo "==> Local build only. No signed update generated (MYGO_UPDATER_PRIVATE_KEY unset)." >&2
fi
ls -lh "$DMG_PATH"
