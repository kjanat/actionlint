package workflowrun

import (
	"errors"
	"strconv"
)

type networkEndpoint struct{ namespace, address string }

// The bridge and all published ports live inside the row's Linux VM.
// A namespace keeper lets crun join the network before starting the image's PID 1.
func (r *run) endpoint(id string) (networkEndpoint, error) {
	if p, ok := r.network[id]; ok {
		return p, nil
	}
	if r.network == nil {
		r.network = map[string]networkEndpoint{}
		if err := r.system("ip link add albr type bridge; ip addr add 172.29.0.1/24 dev albr; ip link set albr up; mkdir -p /run/actionlint-net"); err != nil {
			return networkEndpoint{}, err
		}
	}
	n := len(r.network) + 2
	if n >= 255 {
		return networkEndpoint{}, errors.New("job exceeds available container addresses")
	}
	addr := "172.29.0." + strconv.Itoa(n)
	dev := "al" + strconv.Itoa(n)
	ns := "/run/actionlint-net/" + dev
	script := `unshare -n sleep 2147483647 </dev/null >/dev/null 2>&1 &
pid=$!
original=$(readlink /proc/self/ns/net)
trap 'kill "$pid" 2>/dev/null || :' EXIT
for i in $(seq 1 100); do
	other=$(readlink "/proc/$pid/ns/net") || exit 1
	[ "$other" = "$original" ] || break
	sleep .01
done
[ "$other" != "$original" ] || exit 1
touch "$namespace"; mount --bind "/proc/$pid/ns/net" "$namespace"
ip link add "$dev" type veth
peer=$(ip -o link show | awk -v host="$dev" -F': ' '$2 ~ "@" host "$" {split($2,a,"@");print a[1]}' )
[ -n "$peer" ]
ip link set "$dev" master albr; ip link set "$dev" up; ip link set "$peer" netns "$pid"
nsenter -t "$pid" -n ip link set lo up
nsenter -t "$pid" -n ip addr add "$addr/24" dev "$peer"
nsenter -t "$pid" -n ip link set "$peer" up
nsenter -t "$pid" -n ip route add default via 172.29.0.1`
	err := r.system("namespace=" + quote(ns) + "; dev=" + quote(dev) + "; addr=" + quote(addr) + "\n" + script)
	if err != nil {
		return networkEndpoint{}, err
	}
	ep := networkEndpoint{ns, addr}
	r.network[id] = ep
	return ep, nil
}
