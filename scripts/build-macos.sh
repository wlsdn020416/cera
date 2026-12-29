#!/usr/bin/env bash
# macOS 설치파일 dist/Cera.dmg를 만든다. Apple Silicon과 Intel을 함께 담고, 인증서 없이 ad-hoc 서명만 한다.
# 필요한 것: Xcode Command Line Tools, Go, Node.js(npm), Wails v2 CLI
set -euo pipefail

cd "$(dirname "$0")/.."
root=$PWD
export PATH="$PATH:/usr/local/go/bin:$HOME/go/bin" # go install로 받은 wails는 PATH에 없을 때가 많다

for tool in go npm wails lipo codesign hdiutil plutil; do
	command -v "$tool" >/dev/null || { echo "$tool 을(를) 찾지 못했습니다. README의 '설치파일 만들기'를 확인하세요." >&2; exit 1; }
done

version=$(plutil -extract info.productVersion raw -o - app/wails.json)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Command Line Tools에 링커보다 새로운 SDK가 함께 깔리면 xcrun이 그것을 골라 링크가 실패한다.
# 그럴 때만 도구와 짝이 맞는 기본 SDK(MacOSX.sdk)를 쓴다.
links() { echo 'int main(void){return 0;}' | clang -x c -framework WebKit -o "$work/probe" - 2>/dev/null; }
if [ -z "${SDKROOT:-}" ] && ! links; then
	export SDKROOT=/Library/Developer/CommandLineTools/SDKs/MacOSX.sdk
	links || { echo "macOS SDK로 링크하지 못했습니다. Xcode Command Line Tools를 다시 설치하세요." >&2; exit 1; }
	echo "기본 SDK로 링크할 수 없어 $SDKROOT 을(를) 씁니다."
fi

echo "==> 앱 $version (universal)"
(cd app && wails build -platform darwin/universal -trimpath -m -ldflags "-X main.version=$version")

echo "==> cera CLI (universal)"
for arch in arm64 amd64; do
	CGO_ENABLED=0 GOOS=darwin GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$work/cera-$arch" ./cmd/cera
done

# 빌드 폴더의 앱은 그대로 두고 복사본에 CLI를 넣는다. 개발용 앱이 저장소 bin/ 대신 오래된 CLI를 쓰지 않게 한다.
# 앱 실행 파일은 cera-app이라 대소문자를 구분하지 않는 파일시스템에서도 cera와 겹치지 않는다.
mkdir "$work/dmg"
app="$work/dmg/Cera.app"
ditto app/build/bin/Cera.app "$app"
lipo -create -output "$app/Contents/MacOS/cera" "$work/cera-arm64" "$work/cera-amd64"

echo "==> ad-hoc 서명"
xattr -cr "$app"
# 안쪽 실행 파일부터 서명한다. 번들 서명은 파일을 모두 넣은 뒤 마지막에 한다.
codesign --force --sign - "$app/Contents/MacOS/cera"
codesign --force --sign - "$app"
codesign --verify --deep --strict --verbose=2 "$app"
for bin in cera cera-app; do
	lipo "$app/Contents/MacOS/$bin" -verify_arch arm64 x86_64
done

echo "==> dmg"
ln -s /Applications "$work/dmg/Applications"
hdiutil create -quiet -volname Cera -srcfolder "$work/dmg" -fs HFS+ -format UDZO "$work/Cera.dmg"
hdiutil verify -quiet "$work/Cera.dmg"
mkdir -p dist
mv -f "$work/Cera.dmg" dist/Cera.dmg
echo "완료: $root/dist/Cera.dmg"
echo "릴리스에 올리기 전에 서명 목록을 만드세요: go run ./scripts/update-sign help"
