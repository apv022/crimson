#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PYTHON="${CRIMSON_PYTHON:-python3}"

VENV="${ROOT}/.venv"
VENV_PYTHON="${VENV}/bin/python"
if "${PYTHON}" -c 'import ensurepip' >/dev/null 2>&1; then
  "${PYTHON}" -m venv "${VENV}"
  "${VENV_PYTHON}" -m pip install --upgrade pip
  "${VENV_PYTHON}" -m pip install -r "${ROOT}/kernels/mechanics-requirements.txt"
else
  # Debian/Ubuntu images sometimes omit ensurepip/python3-venv. pip's
  # --python option can target this venv without installing anything globally.
  "${PYTHON}" -m venv --without-pip "${VENV}"
  "${PYTHON}" -m pip --python "${VENV_PYTHON}" install --upgrade pip
  "${PYTHON}" -m pip --python "${VENV_PYTHON}" install -r "${ROOT}/kernels/mechanics-requirements.txt"
fi

printf 'Mechanics runtime ready: %s\n' "${VENV_PYTHON}"
printf 'Crimson will use this project-local environment automatically.\n'
