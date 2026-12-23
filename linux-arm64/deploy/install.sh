#!/usr/bin/env bash
# CampusGuard ARM64 Linux 一键安装 / 卸载脚本。
# 可从发布包目录 CampusGuard-linux-arm64/ 或仓库 linux-arm64/deploy/ 运行。
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

FORCE=0
UNINSTALL=0
PURGE=0

SERVICE_NAME="campusguard"
BIN_DST="/usr/local/bin/campusguard"
SERVICE_DST="/etc/systemd/system/campusguard.service"
CONFIG_DIR="/etc/campusguard"
CONFIG_DST="/etc/campusguard/config.json"
STATE_DIR="/var/lib/campusguard"
LOG_DIR="/var/log/campusguard"
WEB_UI="http://127.0.0.1:17219"

usage() {
  cat <<'EOF'
用法:
  sudo bash install.sh [--force]
  sudo bash install.sh --uninstall [--purge]

选项:
  --force      在非 aarch64/arm64 架构上继续安装（仅用于测试）
  --uninstall  停止并禁用服务，移除二进制与 systemd 单元；默认保留 /etc/campusguard
  --purge      与 --uninstall 一起使用时，同时删除 /etc/campusguard
  -h, --help   显示本帮助
EOF
}

die() {
  echo "错误: $*" >&2
  exit 1
}

need_root() {
  if [[ "${EUID}" -ne 0 ]]; then
    die "需要 root 权限。请使用: sudo bash install.sh"
  fi
}

check_arch() {
  local arch
  arch="$(uname -m)"
  if [[ "${arch}" == "aarch64" || "${arch}" == "arm64" ]]; then
    return 0
  fi
  if [[ "${FORCE}" -eq 1 ]]; then
    echo "警告: 当前架构为 ${arch}，已使用 --force 继续。"
    return 0
  fi
  die "当前架构为 ${arch}，本安装包仅支持 aarch64 或 arm64。如需在其他架构上测试，请加上 --force。"
}

find_first() {
  local candidate
  for candidate in "$@"; do
    if [[ -f "${candidate}" ]]; then
      printf '%s\n' "${candidate}"
      return 0
    fi
  done
  return 1
}

locate_files() {
  BIN_SRC="$(find_first \
    "${SCRIPT_DIR}/campusguard" \
    "${SCRIPT_DIR}/campusguard-linux-arm64" \
    "${SCRIPT_DIR}/../release/campusguard-linux-arm64" \
    "${SCRIPT_DIR}/../release/campusguard" \
    "${SCRIPT_DIR}/release/campusguard-linux-arm64" \
    "${SCRIPT_DIR}/release/campusguard"
  )" || die "未找到 campusguard 或 campusguard-linux-arm64（相对于 ${SCRIPT_DIR}）。仓库内请先执行: bash linux-arm64/scripts/build-arm64.sh"
  BIN_SRC="$(cd "$(dirname "${BIN_SRC}")" && pwd)/$(basename "${BIN_SRC}")"

  SERVICE_SRC="$(find_first \
    "${SCRIPT_DIR}/campusguard.service" \
    "${SCRIPT_DIR}/../deploy/campusguard.service" \
    "${SCRIPT_DIR}/deploy/campusguard.service"
  )" || die "未找到 campusguard.service（相对于 ${SCRIPT_DIR}）。"
  SERVICE_SRC="$(cd "$(dirname "${SERVICE_SRC}")" && pwd)/$(basename "${SERVICE_SRC}")"

  CONFIG_SRC="$(find_first \
    "${SCRIPT_DIR}/config.example.json" \
    "${SCRIPT_DIR}/../deploy/config.example.json" \
    "${SCRIPT_DIR}/deploy/config.example.json"
  )" || die "未找到 config.example.json（相对于 ${SCRIPT_DIR}）。"
  CONFIG_SRC="$(cd "$(dirname "${CONFIG_SRC}")" && pwd)/$(basename "${CONFIG_SRC}")"
}

ensure_user() {
  if id -u "${SERVICE_NAME}" >/dev/null 2>&1; then
    echo "系统用户 ${SERVICE_NAME} 已存在，跳过创建。"
    return 0
  fi
  useradd --system --no-create-home --shell /usr/sbin/nologin "${SERVICE_NAME}"
  echo "已创建系统用户 ${SERVICE_NAME}。"
}

ensure_dirs() {
  install -d -o "${SERVICE_NAME}" -g "${SERVICE_NAME}" -m 0700 "${CONFIG_DIR}"
  install -d -o "${SERVICE_NAME}" -g "${SERVICE_NAME}" -m 0700 "${STATE_DIR}"
  install -d -o "${SERVICE_NAME}" -g "${SERVICE_NAME}" -m 0750 "${LOG_DIR}"
}

install_config() {
  if [[ -f "${CONFIG_DST}" ]]; then
    echo "已存在 ${CONFIG_DST}，保留现有配置，不覆盖。"
    chown "${SERVICE_NAME}:${SERVICE_NAME}" "${CONFIG_DST}"
    chmod 0600 "${CONFIG_DST}"
    return 0
  fi
  install -o "${SERVICE_NAME}" -g "${SERVICE_NAME}" -m 0600 "${CONFIG_SRC}" "${CONFIG_DST}"
  echo "已写入默认配置 ${CONFIG_DST}。"
}

systemd_running() {
  [[ -d /run/systemd/system ]]
}

do_install() {
  need_root
  check_arch
  if ! systemd_running; then
    die "未检测到正在运行的 systemd，无法安装并启用 campusguard.service。"
  fi
  locate_files

  echo "使用二进制: ${BIN_SRC}"
  echo "使用服务单元: ${SERVICE_SRC}"
  echo "使用示例配置: ${CONFIG_SRC}"

  ensure_user
  ensure_dirs
  install_config

  install -m 0755 "${BIN_SRC}" "${BIN_DST}"
  install -m 0644 "${SERVICE_SRC}" "${SERVICE_DST}"

  systemctl daemon-reload
  systemctl enable --now "${SERVICE_NAME}"

  echo
  echo "CampusGuard 已安装并设置为开机自启。"
  echo "本地 Web 管理界面: ${WEB_UI}"
  echo
  systemctl --no-pager --full status "${SERVICE_NAME}" || true
}

do_uninstall() {
  need_root

  if systemd_running; then
    systemctl stop "${SERVICE_NAME}" >/dev/null 2>&1 || true
    systemctl disable "${SERVICE_NAME}" >/dev/null 2>&1 || true
  fi

  rm -f "${SERVICE_DST}"
  rm -f "${BIN_DST}"

  if systemd_running; then
    systemctl daemon-reload
  else
    echo "警告: systemd 未运行，已跳过 systemctl 停止、禁用与 daemon-reload。"
  fi

  if [[ "${PURGE}" -eq 1 ]]; then
    rm -rf "${CONFIG_DIR}"
    echo "已卸载 CampusGuard，并删除 ${CONFIG_DIR}。"
  else
    echo "已卸载 CampusGuard。配置目录 ${CONFIG_DIR} 已保留；如需一并删除请加上 --purge。"
  fi
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --force)
      FORCE=1
      ;;
    --uninstall)
      UNINSTALL=1
      ;;
    --purge)
      PURGE=1
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      usage >&2
      die "未知参数: $1"
      ;;
  esac
  shift
done

if [[ "${PURGE}" -eq 1 && "${UNINSTALL}" -eq 0 ]]; then
  die "--purge 只能与 --uninstall 一起使用。"
fi

if [[ "${UNINSTALL}" -eq 1 ]]; then
  do_uninstall
else
  do_install
fi
