#!/bin/sh
# Checks out the core submodules at the commits recorded in this repository's
# gitlinks: core (getkiko/kiko-core, branch kiko) and core-rs
# (getkiko/kiko-core-rs, branch main).
set -eu
workspace_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
git -C "$workspace_dir" submodule sync -- core core-rs
git -C "$workspace_dir" submodule update --init --recursive -- core core-rs
