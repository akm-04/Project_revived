#!/bin/sh
# Run the committed MRG32K3A_CLIENT_V1 vectors under LuaJIT with JIT on and off.
set -eu
here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
luajit=${LUAJIT:-/home/akm/Chatgpt/EOL_Game/.toolchain/bin/luajit}
for mode in jit-on jit-off; do
  if [ "$mode" = "jit-off" ]; then
    "$luajit" -joff "$here/testdata/run_luajit_vectors.lua" "$here/stream_mrg32k3a.lua" "$here/testdata/mrg32k3a_vectors.json" "$here/testdata/mrg32k3a_check.lua" "$mode"
  else
    "$luajit" "$here/testdata/run_luajit_vectors.lua" "$here/stream_mrg32k3a.lua" "$here/testdata/mrg32k3a_vectors.json" "$here/testdata/mrg32k3a_check.lua" "$mode"
  fi
done
