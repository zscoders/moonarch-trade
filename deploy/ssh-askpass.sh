#!/bin/sh
# OpenSSH reads the password here so stdin stays available for the registry token.
case "${1-}" in
  *[Pp]assword:*) printf '%s\n' "${VPS_PASSWORD:?Missing VPS password}" ;;
  *) exit 1 ;;
esac
