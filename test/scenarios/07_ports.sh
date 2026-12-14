#!/usr/bin/env bash
# ==============================================================================
# Scenario Suite 07: Port Block Allocation & Inspection (PRT-01)
# ==============================================================================

set -uo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source "${SCRIPT_DIR}/common.sh"

ensure_binaries_built

# ------------------------------------------------------------------------------
# PRT-01: Port Block Allocation, Conflict Detection & Inspection
# ------------------------------------------------------------------------------
scenario_start "PRT-01" "Port Manager 50-Port Block Allocation (ADR-006)"
setup_test_sandbox "prt-01"

log_step "Listing registered project 50-port blocks..."
list_out=$(run_orbit port list)
assert_contains "${list_out}" "Port allocations" "Port list header displayed"
assert_contains "${list_out}" "Projects" "Projects count displayed"
assert_contains "${list_out}" "dynamic" "Dynamic port range displayed"

list_json=$(run_orbit port list --json)
assert_json_field "${list_json}" ".schemaVersion" "1" "Port list JSON schemaVersion is 1"
assert_json_field "${list_json}" ".ok" "true" "Port list JSON ok is true"
assert_json_field "${list_json}" "(.data.projects | length) > 0" "true" "Port list JSON includes projects"

log_step "Dynamically allocating port for service in orbit-platform project..."
alloc_out=$(run_orbit port allocate orbit-platform worker-service)
assert_contains "${alloc_out}" "Port allocation" "Allocation confirms success"
assert_contains "${alloc_out}" "worker-service" "Service name displayed in allocation"
assert_contains "${alloc_out}" "WORKER_SERVICE_PORT" "Environment variable export displayed"

alloc_json=$(run_orbit port allocate orbit-platform worker-service --json)
assert_json_field "${alloc_json}" ".schemaVersion" "1" "Port allocate JSON schemaVersion is 1"
assert_json_field "${alloc_json}" ".ok" "true" "Port allocate JSON ok is true"
assert_json_field "${alloc_json}" ".data.service" "worker-service" "Port allocate JSON service matches"
assert_json_field "${alloc_json}" ".data.export" "WORKER_SERVICE_PORT" "Port allocate JSON export matches"

log_step "Testing error handling on unknown project allocation..."
set +e
err_out=$(run_orbit port allocate non-existent-project-xyz my-svc 2>&1)
set -e
assert_contains "${err_out}" "unknown project" "Helpful error message on invalid project"

cleanup_test_sandbox
scenario_end

print_scenario_summary "07_ports.sh"
