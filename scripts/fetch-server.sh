#!/bin/sh
# Downloads one Open Streamer release for linux/amd64 into a directory, checks it, and prints the path of the server.
set -eu
[ $# -eq 2 ] || { echo "usage: $0 v2.x.y DIR" >&2; exit 2; }
name="open-streamer-$1-linux-amd64"
url="https://github.com/ntt0601zcoder/open-streamer/releases/download/$1"
mkdir -p "$2"
cd "$2"
curl -fsSL -O "$url/$name.tar.gz"
curl -fsSL "$url/SHA256SUMS" | grep " [*]\{0,1\}$name.tar.gz\$" | sha256sum -c - >&2
tar -xzf "$name.tar.gz"
echo "$PWD/$name/openstreamer"
