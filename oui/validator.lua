-- Validate the complete typed request in the manager before it reads or writes state.
return {
    list = true,
    profiles = true,
    configure = true,
    refresh = true,
    set_enabled = true,
    rollback = true,
    remove = true,
    tunnel_plan = true,
    tunnel_status = true,
    tunnel_options = true,
    set_kill_switch = true,
    start_tunnel = true,
    stop_tunnel = true,
    save_tunnel_plan = true,
    check_tunnel = true,
    check_destination_url = true,
}
