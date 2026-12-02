#!/bin/sh
# BusyBox nc connects one instance to each accepted socket.
set -eu
cd /tmp/al-results
req=$(mktemp -d req.XXXXXXXXXX)
trap 'rm -rf "$req"' EXIT
cr=$(printf '\r')
read -r method url protocol
case "$method" in GET | POST | HEAD | PUT) ;; *) exit 1 ;; esac
len=0 auth= range= chunked= expect=
while IFS= read -r line; do
	line=${line%"$cr"}
	[ -n "$line" ] || break
	key=$(printf '%s' "${line%%:*}" | tr A-Z a-z)
	value=${line#*:}
	value=${value# }
	case "$key" in
		authorization) auth=$value ;;
		content-length) len=$value ;;
		x-ms-range | range) range=$value ;;
		transfer-encoding) chunked=$value ;;
		expect) expect=$value ;;
	esac
done
case "$len" in '' | *[!0-9]*) exit 1 ;; esac
case "$url" in /blob/*) limit=134217728 ;; *) limit=65536 ;; esac
[ "$len" -le "$limit" ] || exit 1
chunked=$(printf '%s' "$chunked" | tr A-Z a-z)
case "$chunked" in '' | chunked) ;; *) exit 1 ;; esac
if [ "$expect" = 100-continue ]; then printf 'HTTP/1.1 100 Continue\r\n\r\n'; fi
if [ "$chunked" = chunked ]; then
	total=0
	while :; do
		IFS= read -r hex || exit 1
		hex=${hex%"$cr"}
		hex=${hex%%;*}
		case "$hex" in '' | *[![:xdigit:]]*) exit 1 ;; esac
		while [ "${hex#0}" != "$hex" ]; do hex=${hex#0}; done
		if [ -z "$hex" ]; then
			while :; do
				IFS= read -r line || exit 1
				[ "$line" != "$cr" ] || break
			done
			break
		fi
		[ "${#hex}" -le 8 ] || exit 1
		n=$((0x$hex))
		total=$((total + n))
		[ "$total" -le "$limit" ] || exit 1
		head -c "$n"
		IFS= read -r line && [ "$line" = "$cr" ] || exit 1
	done >"$req/body"
else
	head -c "$len" >"$req/body"
	[ "$(wc -c <"$req/body")" -eq "$len" ] || exit 1
fi
printf '%s\n' "$method" "$url" "$auth" "$range" >"$req/request"
touch "$req/ready"
while [ ! -f "$req/sent" ]; do
	if [ -f "$req/failed" ]; then
		printf 'HTTP/1.1 500 Internal Server Error\r\nConnection: close\r\nContent-Length: 0\r\n\r\n'
		exit 0
	fi
	sleep .02
done
cat "$req/headers" "$req/reply"
