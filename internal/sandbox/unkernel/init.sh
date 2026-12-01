#!/bin/sh
export PATH=/bin:/sbin:/usr/bin:/usr/sbin
mount -t devtmpfs devtmpfs /dev
mount -t proc proc /proc
mount -t sysfs sysfs /sys
mkdir -p /tmp /workspace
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
			: >/tmp/al-env
			: >/tmp/al-output
			(
				ulimit -f 2048
				exec sh /tmp/al-request.sh
			) </dev/null >/tmp/al-stdout 2>/tmp/al-stderr
			status=$?
			printf 'actionlint-result %d\n' "$status"
			for file in /tmp/al-stdout /tmp/al-stderr /tmp/al-env /tmp/al-output; do
				base64 -w 0 "$file"
				printf '\n'
			done
			;;
		stop) exec poweroff -f ;;
	esac
done
