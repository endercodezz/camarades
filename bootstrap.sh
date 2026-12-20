#!/bin/sh
set -eu
umask 077
generate() {
  if [ ! -s "$1" ]; then
    head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n' > "$1.tmp"
    test "$(wc -c < "$1.tmp")" -eq 64
    mv "$1.tmp" "$1"
  fi
}
generate /appkeys/ADMIN_TOKEN
generate /appkeys/MASTER_KEY
generate /appkeys/POSTGRES_PASSWORD
cp /appkeys/POSTGRES_PASSWORD /dbkey/password
generate /dbkey/rootpassword
chown 70:70 /dbkey/password /dbkey/rootpassword
chown 10001:10001 /appkeys/*
chmod 400 /appkeys/* /dbkey/*
