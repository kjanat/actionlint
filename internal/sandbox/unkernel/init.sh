#!/bin/sh
export PATH=/bin:/sbin:/usr/bin:/usr/sbin
mount -t devtmpfs devtmpfs /dev
mount -t proc proc /proc
mount -t sysfs sysfs /sys
mkdir -p /tmp /workspace /run/actionlint-files
stty -echo
printf 'actionlint-ready\n'
while IFS= read -r line; do
	case "$line" in
		data\ *)
			printf '%s' "${line#data }" >>/tmp/al-request.b64
			printf 'actionlint-ack\n'
			;;
		exec)
			base64 -d /tmp/al-request.b64 >/tmp/al-request.sh || exit 1
			rm /tmp/al-request.b64
			: >/run/actionlint-files/env
			: >/run/actionlint-files/output
			: >/run/actionlint-files/path
			: >/run/actionlint-files/state
			(
				exec sh /tmp/al-request.sh
			) </dev/null >/tmp/al-stdout 2>/tmp/al-stderr
			status=$?
			printf 'actionlint-result %d\n' "$status"
			for file in /tmp/al-stdout /tmp/al-stderr /run/actionlint-files/env /run/actionlint-files/output /run/actionlint-files/path /run/actionlint-files/state; do
				head -c 1048576 "$file" | base64 -w 0
				printf '\n'
			done
			;;
		stop) exec poweroff -f ;;
	esac
done
