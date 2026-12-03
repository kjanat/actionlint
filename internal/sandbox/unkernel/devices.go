package unkernel

// Headless device probes return Linux -ENODEV. The emulator uses its CPU
// interpreter when the host advertises no JIT capabilities.
func headlessImport(name string) (uint64, bool) {
	switch name {
	case "wasm_snapshot_point":
		return ^uint64(94), true
	case "wasm_driver_block_info",
		"wasm_driver_block_submit",
		"wasm_driver_net_init",
		"wasm_driver_fb_init",
		"wasm_driver_input_init",
		"wasm_driver_sound_init",
		"wasm_driver_camera_init",
		"wasm_driver_vsock_init",
		"wasm_driver_vsock_send",
		"wasm_driver_shm_init",
		"wasm_driver_virtio_set_features",
		"wasm_driver_virtio_queue_set",
		"wasm_driver_serial_init",
		"wasm_driver_serial_open",
		"wasm_driver_bt_init",
		"wasm_driver_bt_info",
		"wasm_driver_bt_open",
		"wasm_driver_bt_send",
		"wasm_driver_usb_init",
		"wasm_driver_usb_port_op",
		"wasm_driver_usb_submit":
		return ^uint64(18), true
	case "kw_host_jit_compile":
		return ^uint64(0), true
	case "wasm_dump_stacktrace",
		"wasm_driver_console_size",
		"wasm_driver_block_reap",
		"wasm_driver_net_rx_len",
		"wasm_driver_net_recv",
		"wasm_driver_net_send",
		"wasm_driver_fb_attach",
		"wasm_driver_fb_mode",
		"wasm_driver_input_read",
		"wasm_driver_input_state",
		"wasm_driver_sound_event",
		"wasm_driver_sound_write",
		"wasm_driver_sound_capture_event",
		"wasm_driver_sound_read",
		"wasm_driver_camera_stream",
		"wasm_driver_camera_frame",
		"wasm_driver_vsock_rx_len",
		"wasm_driver_vsock_recv",
		"wasm_driver_vsock_keep",
		"wasm_driver_shm_request",
		"wasm_driver_shm_attach",
		"wasm_driver_shm_detach",
		"wasm_driver_shm_reply",
		"wasm_driver_virtio_init",
		"wasm_driver_virtio_features",
		"wasm_driver_virtio_config",
		"wasm_driver_virtio_status",
		"wasm_driver_virtio_queue_max",
		"wasm_driver_virtio_notify",
		"wasm_driver_virtio_interrupt",
		"wasm_driver_serial_close",
		"wasm_driver_serial_config",
		"wasm_driver_serial_write",
		"wasm_driver_serial_read",
		"wasm_driver_serial_set_signals",
		"wasm_driver_serial_status",
		"wasm_driver_bt_status",
		"wasm_driver_bt_close",
		"wasm_driver_bt_rx_len",
		"wasm_driver_bt_recv",
		"wasm_driver_usb_port",
		"wasm_driver_usb_changed",
		"wasm_driver_usb_cancel",
		"wasm_driver_usb_reap",
		"kw_host_jit_caps",
		"kw_host_jit_free":
		return 0, true
	default:
		return 0, false
	}
}
