#!/bin/sh
set -eu

output=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT

version=0.27.65
expected='0QTh76+HCfE2xCgXqYECquxvuizrnsGyIbdNsXRHDtQdsdKnc4Aa8Mi110hKxyv+InjdEqI9UV9+WOFitg3c+w=='
if [ "$#" -gt 0 ]; then
  cp "$1" "$stage/auth-ui.tgz"
else
  curl -fsSL "https://registry.npmjs.org/@sneat/auth-ui/-/auth-ui-$version.tgz" -o "$stage/auth-ui.tgz"
fi
actual=$(openssl dgst -sha512 -binary "$stage/auth-ui.tgz" | openssl base64 -A)
if [ "$actual" != "$expected" ]; then
  echo 'Unexpected @sneat/auth-ui package digest' >&2
  exit 1
fi

cd "$stage"
tar -xf auth-ui.tgz package/browser/main.js package/browser/3rdpartylicenses.txt \
  package/esm2022/web-component/firebase/index.js
cat > register.mjs <<'EOF'
import { defineSneatSignIn } from './package/browser/main.js';
export { createFirebaseSignInActions } from './package/esm2022/web-component/firebase/index.js';
defineSneatSignIn();
EOF

esbuild() {
  if [ -n "${ESBUILD:-}" ]; then
    "$ESBUILD" "$@"
  else
    npx --yes --package esbuild@0.28.2 esbuild "$@"
  fi
}
[ "$(esbuild --version)" = 0.28.2 ]
esbuild register.mjs --bundle --format=iife --global-name=SneatMCPAuth --minify --outfile=sign-in.js
{
  cat sign-in.js
  printf '\n/*!\n'
  sed -e 's@\*/@* /@g' -e 's/[[:blank:]]*$//' package/browser/3rdpartylicenses.txt
  printf '\n*/\n'
} > "$output/sign-in.js"
