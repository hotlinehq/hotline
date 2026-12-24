#!/usr/bin/env bash
# Checks when program-sbom.sh refuses to write one SBOM for all programs. A
# stand-in for go prints the "program" as its list of libraries, and stands in
# for the tool that writes the SBOM.
#   usage: program-sbom-test.sh
set -u
here=$(cd "$(dirname "$0")" && pwd)
failures=0
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/bin"
cat > "$work/bin/go" <<'STUB'
#!/usr/bin/env bash
if [ "$1" = version ]; then cat "$3"; exit; fi
# Anything but the finished Linux program as the source gives an SBOM with other
# versions, so it is refused here.
[[ "$1 $2 $3" = "run github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod@"*" bin" ]] || exit 1
[[ "${@: -1}" = */hotline-proxy_edge_linux_amd64/hotline-proxy && -f "${@: -1}" ]] || exit 1
while [ "$1" != -output ]; do shift; done
echo written > "$2"
STUB
chmod +x "$work/bin/go"

# check NAME WANT LINUX MAC fails when the script does not end as wanted, given
# the libraries of the programs. WANT is written or refused.
check() {
  local folder="$work/dist" got=refused
  rm -rf "$folder"
  mkdir "$folder"
  for system in linux_amd64 linux_arm64; do
    printf '%b' "$3" > "$work/hotline-proxy"
    tar -C "$work" -czf "$folder/hotline-proxy_edge_$system.tar.gz" hotline-proxy
  done
  printf '%b' "$4" > "$work/hotline-proxy"
  tar -C "$work" -czf "$folder/hotline-proxy_edge_darwin_arm64.tar.gz" hotline-proxy
  PATH="$work/bin:$PATH" bash "$here/program-sbom.sh" "$folder" edge > /dev/null 2>&1 &&
    [ -f "$folder/hotline-proxy_edge_sbom.cdx.json" ] && got=written
  if [ "$got" = "$2" ]; then
    echo "ok: $1"
  else
    echo "FAIL: $1: $got, want $2" >&2
    failures=$((failures + 1))
  fi
}

net='\tdep\tgolang.org/x/net\tv0.65.0\th1:a=\n'
check "the same libraries" written "$net" "$net"
check "another version in one program" refused "$net" '\tdep\tgolang.org/x/net\tv0.63.0\th1:b=\n'
check "another replacement in one program" refused "$net\t=>\tone.example/net\tv1.0.0\th1:c=\n" "$net\t=>\tone.example/net\tv1.0.1\th1:d=\n"
check "programs that list no library" refused 'go1.27.4\n' 'go1.27.4\n'
exit $((failures > 0))
