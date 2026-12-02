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
[ "$len" -le 134217728 ] || exit 1
if [ "$expect" = 100-continue ]; then printf 'HTTP/1.1 100 Continue\r\n\r\n'; fi
if [ "$chunked" = chunked ]; then
	total=0
	while IFS= read -r hex; do
		hex=${hex%"$cr"}
		hex=${hex%%;*}
		case "$hex" in '' | *[![:xdigit:]]*) exit 1 ;; esac
		n=$((0x$hex))
		[ "$n" -gt 0 ] || break
		total=$((total + n))
		[ "$total" -le 134217728 ] || exit 1
		head -c "$n"
		IFS= read -r line
	done >"$req/body"
else
	head -c "$len" >"$req/body"
fi
printf '%s\n' "$method" "$url" "$auth" "$range" >"$req/request"
touch "$req/ready"
while [ ! -f "$req/sent" ]; do sleep .02; done
cat "$req/headers" "$req/reply"
