#!/usr/bin/env bash
# CampusGuard macOS (Apple Silicon) 用户级 LaunchAgent 安装 / 卸载脚本。
# 无需 root；可从发布包目录或仓库 linux-arm64/deploy/ 运行。
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

FORCE=0
UNINSTALL=0
PURGE=0

LABEL="com.campusguard"
SUPPORT_DIR="${HOME}/Library/Application Support/CampusGuard"
BIN_DST="${SUPPORT_DIR}/campusguard"
PLIST_DST="${HOME}/Library/LaunchAgents/${LABEL}.plist"
CONFIG_DST="${SUPPORT_DIR}/config.json"
LOG_DIR="${SUPPORT_DIR}/logs"
WEB_UI="http://127.0.0.1:17219"
GUI_DOMAIN="gui/$(id -u)"

usage() {
  cat <<'EOF'
用法:
  bash install-macos.sh [--force]
  bash install-macos.sh --uninstall [--purge]

选项:
  --force      在非 arm64 架构上继续安装（仅用于测试）
  --uninstall  停止 LaunchAgent 并移除二进制与 plist；默认保留配置目录
  --purge      与 --uninstall 一起使用时，同时删除 ~/Library/Application Support/CampusGuard
  -h, --help   显示本帮助
EOF
}

die() {
  echo "错误: $*" >&2
  exit 1
}

check_arch() {
  local arch
  arch="$(uname -m)"
  if [[ "${arch}" == "arm64" || "${arch}" == "aarch64" ]]; then
    return 0
  fi
  if [[ "${FORCE}" -eq 1 ]]; then
    echo "警告: 当前架构为 ${arch}，已使用 --force 继续。"
    return 0
  fi
  die "当前架构为 ${arch}，本安装包仅支持 Apple Silicon (arm64)。如需测试，请加上 --force。"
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
    "${SCRIPT_DIR}/campusguard-darwin-arm64" \
    "${SCRIPT_DIR}/../release/campusguard-darwin-arm64" \
    "${SCRIPT_DIR}/../release/campusguard" \
    "${SCRIPT_DIR}/release/campusguard-darwin-arm64" \
    "${SCRIPT_DIR}/release/campusguard"
  )" || die "未找到 campusguard 二进制（相对于 ${SCRIPT_DIR}）。仓库内请先执行: bash linux-arm64/scripts/build-all.sh"
  BIN_SRC="$(cd "$(dirname "${BIN_SRC}")" && pwd)/$(basename "${BIN_SRC}")"

  PLIST_SRC="$(find_first \
    "${SCRIPT_DIR}/com.campusguard.plist" \
    "${SCRIPT_DIR}/../deploy/com.campusguard.plist" \
    "${SCRIPT_DIR}/deploy/com.campusguard.plist"
  )" || die "未找到 com.campusguard.plist（相对于 ${SCRIPT_DIR}）。"
  PLIST_SRC="$(cd "$(dirname "${PLIST_SRC}")" && pwd)/$(basename "${PLIST_SRC}")"

  CONFIG_SRC="$(find_first \
    "${SCRIPT_DIR}/config.example.json" \
    "${SCRIPT_DIR}/../deploy/config.example.json" \
    "${SCRIPT_DIR}/deploy/config.example.json"
  )" || die "未找到 config.example.json（相对于 ${SCRIPT_DIR}）。"
  CONFIG_SRC="$(cd "$(dirname "${CONFIG_SRC}")" && pwd)/$(basename "${CONFIG_SRC}")"
}

write_plist() {
  mkdir -p "${HOME}/Library/LaunchAgents" "${LOG_DIR}"
  sed \
    -e "s|__CAMPUSGUARD_BIN__|${BIN_DST}|g" \
    -e "s|__CAMPUSGUARD_HOME__|${SUPPORT_DIR}|g" \
    "${PLIST_SRC}" > "${PLIST_DST}"
  chmod 0644 "${PLIST_DST}"
}

reload_agent() {
  launchctl bootout "${GUI_DOMAIN}/${LABEL}" >/dev/null 2>&1 || true
  launchctl bootstrap "${GUI_DOMAIN}" "${PLIST_DST}"
  launchctl enable "${GUI_DOMAIN}/${LABEL}" >/dev/null 2>&1 || true
  launchctl kickstart -k "${GUI_DOMAIN}/${LABEL}"
}

do_install() {
  check_arch
  locate_files

  echo "使用二进制: ${BIN_SRC}"
  echo "使用 LaunchAgent: ${PLIST_SRC}"
  echo "使用示例配置: ${CONFIG_SRC}"

  mkdir -p "${SUPPORT_DIR}" "${LOG_DIR}"
  chmod 0700 "${SUPPORT_DIR}"
  chmod 0750 "${LOG_DIR}"

  if [[ -f "${CONFIG_DST}" ]]; then
    echo "已存在 ${CONFIG_DST}，保留现有配置，不覆盖。"
    chmod 0600 "${CONFIG_DST}"
  else
    cp "${CONFIG_SRC}" "${CONFIG_DST}"
    chmod 0600 "${CONFIG_DST}"
    echo "已写入默认配置 ${CONFIG_DST}。"
  fi

  install -m 0755 "${BIN_SRC}" "${BIN_DST}" 2>/dev/null || {
    cp "${BIN_SRC}" "${BIN_DST}"
    chmod 0755 "${BIN_DST}"
  }
  write_plist
  reload_agent

  echo
  echo "CampusGuard 已安装为当前用户的 LaunchAgent，登录后自动启动。"
  echo "本地 Web 管理界面: ${WEB_UI}"
  echo "配置目录: ${SUPPORT_DIR}"
  launchctl print "${GUI_DOMAIN}/${LABEL}" 2>/dev/null | head -n 20 || true
}

do_uninstall() {
  launchctl bootout "${GUI_DOMAIN}/${LABEL}" >/dev/null 2>&1 || true
  rm -f "${PLIST_DST}"
  rm -f "${BIN_DST}"

  if [[ "${PURGE}" -eq 1 ]]; then
    rm -rf "${SUPPORT_DIR}"
    echo "已卸载 CampusGuard，并删除 ${SUPPORT_DIR}。"
  else
    echo "已卸载 CampusGuard。配置目录 ${SUPPORT_DIR} 已保留；如需一并删除请加上 --purge。"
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
