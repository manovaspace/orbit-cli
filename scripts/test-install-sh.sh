#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
INSTALL_SH="${REPO_ROOT}/install.sh"

WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT

pass() {
  echo "PASS: $1"
}

fail() {
  echo "FAIL: $1" >&2
  exit 1
}

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{ print $1 }'
  else
    shasum -a 256 "$1" | awk '{ print $1 }'
  fi
}

RELEASE_DIR="${WORK_DIR}/release"
mkdir -p "$RELEASE_DIR"

for bin_name in orbit-linux-amd64 orbit-darwin-arm64; do
  cat > "${RELEASE_DIR}/${bin_name}" <<'EOF'
#!/usr/bin/env sh
echo "fake-orbit $*"
EOF
  chmod 755 "${RELEASE_DIR}/${bin_name}"
done

(
  cd "$RELEASE_DIR"
  printf '%s  %s\n' "$(sha256_file orbit-linux-amd64)" "orbit-linux-amd64" > checksums.txt
  printf '%s  %s\n' "$(sha256_file orbit-darwin-arm64)" "orbit-darwin-arm64" >> checksums.txt
)

# (a) Linux x86_64 with trailing args (`-- version`)
HOME_A="${WORK_DIR}/case-a/home"
DIR_A="${WORK_DIR}/case-a/bin"
mkdir -p "$HOME_A"
out_a="$(
  HOME="$HOME_A" \
  ORBIT_INSTALL_DIR="$DIR_A" \
  ORBIT_INSTALL_ALLOW_INSECURE_BASE_URL=1 \
  ORBIT_RELEASE_BASE_URL="file://${RELEASE_DIR}" \
  ORBIT_INSTALL_UNAME_S=Linux \
  ORBIT_INSTALL_UNAME_M=x86_64 \
  bash "$INSTALL_SH" -- version </dev/null
)"
if [ "$out_a" = "fake-orbit version" ]; then
  pass "linux/amd64 -- version prints fake-orbit version"
else
  fail "linux/amd64 -- version got: ${out_a}"
fi

# (b) Tampered checksums.txt exits 1 and installs nothing new
BAD_RELEASE_DIR="${WORK_DIR}/release-bad"
mkdir -p "$BAD_RELEASE_DIR"
cp "${RELEASE_DIR}/orbit-linux-amd64" "${BAD_RELEASE_DIR}/orbit-linux-amd64"
echo "0000000000000000000000000000000000000000000000000000000000000000  orbit-linux-amd64" > "${BAD_RELEASE_DIR}/checksums.txt"

HOME_B="${WORK_DIR}/case-b/home"
DIR_B="${WORK_DIR}/case-b/bin"
mkdir -p "$HOME_B"
set +e
err_b="$(
  HOME="$HOME_B" \
  ORBIT_INSTALL_DIR="$DIR_B" \
  ORBIT_INSTALL_ALLOW_INSECURE_BASE_URL=1 \
  ORBIT_RELEASE_BASE_URL="file://${BAD_RELEASE_DIR}" \
  ORBIT_INSTALL_UNAME_S=Linux \
  ORBIT_INSTALL_UNAME_M=x86_64 \
  bash "$INSTALL_SH" </dev/null 2>&1
)"
rc_b=$?
set -e
if [ "$rc_b" -ne 1 ]; then
  fail "tampered checksum expected exit 1, got ${rc_b} (${err_b})"
fi
if [ -e "${DIR_B}/orbit" ] || [ -e "${DIR_B}/o" ]; then
  fail "tampered checksum must not install orbit or o"
fi
pass "tampered checksums.txt exits 1 and installs nothing"

# (c) No args prints Next: o setup, PATH hint, and creates orbit + o link; -y/--yes/ORBIT_YES are silent no-ops
HOME_C="${WORK_DIR}/case-c/home"
DIR_C="${HOME_C}/.local/bin"
mkdir -p "$HOME_C"
out_c="$(
  HOME="$HOME_C" \
  ORBIT_INSTALL_DIR="$DIR_C" \
  ORBIT_INSTALL_ALLOW_INSECURE_BASE_URL=1 \
  ORBIT_RELEASE_BASE_URL="file://${RELEASE_DIR}" \
  ORBIT_INSTALL_UNAME_S=Linux \
  ORBIT_INSTALL_UNAME_M=x86_64 \
  ORBIT_YES=1 \
  bash "$INSTALL_SH" -y --yes </dev/null
)"
echo "$out_c" | grep -q "Orbit local installed to ${DIR_C}/orbit" || fail "missing installed-to line: ${out_c}"
echo "$out_c" | grep -q "Next: o setup" || fail "missing Next: o setup line: ${out_c}"
echo "$out_c" | grep -Fq "export PATH=\"\$HOME/.local/bin:\$PATH\"" || fail "missing PATH hint: ${out_c}"
[ -x "${DIR_C}/orbit" ] || fail "orbit binary not executable at ${DIR_C}/orbit"
[ -L "${DIR_C}/o" ] || fail "o symlink missing at ${DIR_C}/o"
pass "no args prints Next: o setup, PATH hint, and creates orbit + o symlink"

# (d) Linux aarch64 exits 1
HOME_D="${WORK_DIR}/case-d/home"
DIR_D="${WORK_DIR}/case-d/bin"
mkdir -p "$HOME_D"
set +e
err_d="$(
  HOME="$HOME_D" \
  ORBIT_INSTALL_DIR="$DIR_D" \
  ORBIT_INSTALL_ALLOW_INSECURE_BASE_URL=1 \
  ORBIT_RELEASE_BASE_URL="file://${RELEASE_DIR}" \
  ORBIT_INSTALL_UNAME_S=Linux \
  ORBIT_INSTALL_UNAME_M=aarch64 \
  bash "$INSTALL_SH" </dev/null 2>&1
)"
rc_d=$?
set -e
if [ "$rc_d" -ne 1 ]; then
  fail "linux/aarch64 expected exit 1, got ${rc_d} (${err_d})"
fi
pass "linux/aarch64 exits 1"

# (e) Darwin arm64 with `-- version`
HOME_E="${WORK_DIR}/case-e/home"
DIR_E="${WORK_DIR}/case-e/bin"
mkdir -p "$HOME_E"
out_e="$(
  HOME="$HOME_E" \
  ORBIT_INSTALL_DIR="$DIR_E" \
  ORBIT_INSTALL_ALLOW_INSECURE_BASE_URL=1 \
  ORBIT_RELEASE_BASE_URL="file://${RELEASE_DIR}" \
  ORBIT_INSTALL_UNAME_S=Darwin \
  ORBIT_INSTALL_UNAME_M=arm64 \
  bash "$INSTALL_SH" -- version </dev/null
)"
if [ "$out_e" = "fake-orbit version" ]; then
  pass "darwin/arm64 -- version prints fake-orbit version"
else
  fail "darwin/arm64 -- version got: ${out_e}"
fi

# (f) wget fallback with file:// URL (no curl in PATH)
WGET_BIN="${WORK_DIR}/wget-only-bin"
mkdir -p "$WGET_BIN"
for tool in awk bash cat chmod cp cut env grep head id ln mkdir mktemp mv rm sh sha256sum shasum uname; do
  if tool_path="$(command -v "$tool" 2>/dev/null)"; then
    ln -sf "$tool_path" "${WGET_BIN}/${tool}"
  fi
done
cat > "${WGET_BIN}/wget" <<'EOF'
#!/usr/bin/env sh
echo "unexpected network wget call: $*" >&2
exit 1
EOF
chmod 755 "${WGET_BIN}/wget"

HOME_F="${WORK_DIR}/case-f/home"
DIR_F="${WORK_DIR}/case-f/bin"
mkdir -p "$HOME_F"
out_f="$(
  PATH="$WGET_BIN" \
  HOME="$HOME_F" \
  ORBIT_INSTALL_DIR="$DIR_F" \
  ORBIT_INSTALL_ALLOW_INSECURE_BASE_URL=1 \
  ORBIT_RELEASE_BASE_URL="file://${RELEASE_DIR}" \
  ORBIT_INSTALL_UNAME_S=Linux \
  ORBIT_INSTALL_UNAME_M=x86_64 \
  bash "$INSTALL_SH" -- version </dev/null
)"
if [ "$out_f" = "fake-orbit version" ]; then
  pass "wget fallback handles file:// release URL without curl"
else
  fail "wget fallback got: ${out_f}"
fi

# (g) Root refusal and ORBIT_ALLOW_ROOT=1 override
ROOT_BIN="${WORK_DIR}/root-bin"
mkdir -p "$ROOT_BIN"
cat > "${ROOT_BIN}/id" <<'EOF'
#!/usr/bin/env sh
if [ "${1:-}" = "-u" ]; then
  echo 0
  exit 0
fi
exec /usr/bin/id "$@"
EOF
chmod 755 "${ROOT_BIN}/id"

HOME_G="${WORK_DIR}/case-g/home"
DIR_G="${WORK_DIR}/case-g/bin"
mkdir -p "$HOME_G"
set +e
err_g="$(
  PATH="${ROOT_BIN}:${PATH}" \
  HOME="$HOME_G" \
  ORBIT_INSTALL_DIR="$DIR_G" \
  ORBIT_INSTALL_ALLOW_INSECURE_BASE_URL=1 \
  ORBIT_RELEASE_BASE_URL="file://${RELEASE_DIR}" \
  ORBIT_INSTALL_UNAME_S=Linux \
  ORBIT_INSTALL_UNAME_M=x86_64 \
  bash "$INSTALL_SH" </dev/null 2>&1
)"
rc_g=$?
set -e
if [ "$rc_g" -ne 1 ]; then
  fail "root check expected exit 1, got ${rc_g}"
fi
echo "$err_g" | grep -q "Do not run install.sh as root" || fail "missing root refusal message: ${err_g}"

out_g2="$(
  PATH="${ROOT_BIN}:${PATH}" \
  HOME="$HOME_G" \
  ORBIT_INSTALL_DIR="$DIR_G" \
  ORBIT_INSTALL_ALLOW_INSECURE_BASE_URL=1 \
  ORBIT_RELEASE_BASE_URL="file://${RELEASE_DIR}" \
  ORBIT_INSTALL_UNAME_S=Linux \
  ORBIT_INSTALL_UNAME_M=x86_64 \
  ORBIT_ALLOW_ROOT=1 \
  bash "$INSTALL_SH" -- version </dev/null
)"
if [ "$out_g2" = "fake-orbit version" ]; then
  pass "root refused without ORBIT_ALLOW_ROOT=1 and allowed with ORBIT_ALLOW_ROOT=1"
else
  fail "ORBIT_ALLOW_ROOT=1 got: ${out_g2}"
fi

# (h) Reject http:// and file:// ORBIT_RELEASE_BASE_URL without opt-in, and reject non-loopback http:// even with opt-in
HOME_H="${WORK_DIR}/case-h/home"
DIR_H="${WORK_DIR}/case-h/bin"
mkdir -p "$HOME_H"

for bad_url in "file://${RELEASE_DIR}" "http://127.0.0.1:8080/rel" "http://localhost:8080/rel" "http://example.com/rel"; do
  set +e
  err_h="$(
    HOME="$HOME_H" \
    ORBIT_INSTALL_DIR="$DIR_H" \
    ORBIT_RELEASE_BASE_URL="$bad_url" \
    ORBIT_INSTALL_UNAME_S=Linux \
    ORBIT_INSTALL_UNAME_M=x86_64 \
    bash "$INSTALL_SH" </dev/null 2>&1
  )"
  rc_h=$?
  set -e
  if [ "$rc_h" -ne 1 ]; then
    fail "expected exit 1 for ${bad_url} without opt-in, got ${rc_h} (${err_h})"
  fi
done

set +e
err_h2="$(
  HOME="$HOME_H" \
  ORBIT_INSTALL_DIR="$DIR_H" \
  ORBIT_INSTALL_ALLOW_INSECURE_BASE_URL=1 \
  ORBIT_RELEASE_BASE_URL="http://example.com/rel" \
  ORBIT_INSTALL_UNAME_S=Linux \
  ORBIT_INSTALL_UNAME_M=x86_64 \
  bash "$INSTALL_SH" </dev/null 2>&1
)"
rc_h2=$?
set -e
if [ "$rc_h2" -ne 1 ]; then
  fail "expected exit 1 for non-loopback http:// even with opt-in, got ${rc_h2} (${err_h2})"
fi

set +e
err_h3="$(
  HOME="$HOME_H" \
  ORBIT_INSTALL_DIR="$DIR_H" \
  ORBIT_INSTALL_ALLOW_INSECURE_BASE_URL=1 \
  ORBIT_RELEASE_BASE_URL="http://localhost.evil.com/rel" \
  ORBIT_INSTALL_UNAME_S=Linux \
  ORBIT_INSTALL_UNAME_M=x86_64 \
  bash "$INSTALL_SH" </dev/null 2>&1
)"
rc_h3=$?
set -e
if [ "$rc_h3" -ne 1 ]; then
  fail "expected exit 1 for http://localhost.evil.com even with opt-in, got ${rc_h3} (${err_h3})"
fi
pass "rejects http:// and file:// without opt-in and non-loopback http:// with opt-in"

# (i) Reject invalid SemVer ORBIT_VERSION
HOME_I="${WORK_DIR}/case-i/home"
DIR_I="${WORK_DIR}/case-i/bin"
mkdir -p "$HOME_I"

for bad_ver in "../evil" "0.23.0" "v1.2" "v1.2.3/../../foo" "v1.2.3;id"; do
  set +e
  err_i="$(
    HOME="$HOME_I" \
    ORBIT_INSTALL_DIR="$DIR_I" \
    ORBIT_INSTALL_ALLOW_INSECURE_BASE_URL=1 \
    ORBIT_RELEASE_BASE_URL="file://${RELEASE_DIR}" \
    ORBIT_VERSION="$bad_ver" \
    ORBIT_INSTALL_UNAME_S=Linux \
    ORBIT_INSTALL_UNAME_M=x86_64 \
    bash "$INSTALL_SH" </dev/null 2>&1
  )"
  rc_i=$?
  set -e
  if [ "$rc_i" -ne 1 ]; then
    fail "expected exit 1 for invalid ORBIT_VERSION=${bad_ver}, got ${rc_i} (${err_i})"
  fi
done
pass "rejects invalid SemVer ORBIT_VERSION"

# (j) Fail closed on GitHub release version lookup failure and invalid LATEST_TAG (no silent v0.23.0 fallback)
FAIL_CURL_BIN="${WORK_DIR}/fail-curl-bin"
mkdir -p "$FAIL_CURL_BIN"
for tool in awk bash cat chmod cp cut env grep head id ln mkdir mktemp mv rm sh sha256sum shasum uname; do
  if tool_path="$(command -v "$tool" 2>/dev/null)"; then
    ln -sf "$tool_path" "${FAIL_CURL_BIN}/${tool}"
  fi
done
cat > "${FAIL_CURL_BIN}/curl" <<'EOF'
#!/usr/bin/env sh
exit 22
EOF
chmod 755 "${FAIL_CURL_BIN}/curl"

HOME_J="${WORK_DIR}/case-j/home"
DIR_J="${WORK_DIR}/case-j/bin"
mkdir -p "$HOME_J"
set +e
err_j="$(
  PATH="$FAIL_CURL_BIN" \
  HOME="$HOME_J" \
  ORBIT_INSTALL_DIR="$DIR_J" \
  ORBIT_INSTALL_UNAME_S=Linux \
  ORBIT_INSTALL_UNAME_M=x86_64 \
  bash "$INSTALL_SH" </dev/null 2>&1
)"
rc_j=$?
set -e
if [ "$rc_j" -ne 1 ]; then
  fail "expected exit 1 on failed GitHub API lookup, got ${rc_j} (${err_j})"
fi
echo "$err_j" | grep -q "Failed to determine latest Orbit release version" || fail "missing lookup failure message: ${err_j}"

cat > "${FAIL_CURL_BIN}/curl" <<'EOF'
#!/usr/bin/env sh
printf '{"tag_name": "../bad-tag"}\n'
EOF
chmod 755 "${FAIL_CURL_BIN}/curl"
set +e
err_j2="$(
  PATH="$FAIL_CURL_BIN" \
  HOME="$HOME_J" \
  ORBIT_INSTALL_DIR="$DIR_J" \
  ORBIT_INSTALL_UNAME_S=Linux \
  ORBIT_INSTALL_UNAME_M=x86_64 \
  bash "$INSTALL_SH" </dev/null 2>&1
)"
rc_j2=$?
set -e
if [ "$rc_j2" -ne 1 ]; then
  fail "expected exit 1 on invalid LATEST_TAG, got ${rc_j2} (${err_j2})"
fi
echo "$err_j2" | grep -q "Invalid Orbit version" || fail "missing invalid version message: ${err_j2}"
pass "fails closed on GitHub release lookup failure and invalid LATEST_TAG"
