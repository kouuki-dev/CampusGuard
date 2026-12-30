#!/usr/bin/env bash
# CampusGuard Linux 一键安装 / 卸载脚本（linux/arm64 与 linux/amd64）。
# 可从发布包目录或仓库 linux-arm64/deploy/ 运行。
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
  --force      在非 amd64/x86_64/arm64/aarch64 架构上继续安装（仅用于测试）；
               不会跳过 amd64 与 arm64 之间的二进制架构校验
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

# 输出本机架构（arm64 / amd64），其他架构输出空字符串。
host_arch() {
  case "$(uname -m)" in
    aarch64|arm64) echo arm64 ;;
    x86_64|amd64) echo amd64 ;;
  esac
}

# 读取 ELF 头中的 e_machine，输出 arm64 / amd64；无法识别时输出 unknown。
binary_arch() {
  local header
  header="$(od -An -v -tx1 -N20 "$1" | tr -d ' \n')"
  # 7f454c46=ELF，02=64 位，01=小端；第 18-19 字节为 e_machine。
  if [[ "${header:0:12}" != "7f454c460201" ]]; then
    echo unknown
    return 0
  fi
  case "${header:36:4}" in
    b700) echo arm64 ;;
    3e00) echo amd64 ;;
    *) echo unknown ;;
  esac
}

check_arch() {
  local arch
  if [[ -n "$(host_arch)" ]]; then
    return 0
  fi
  arch="$(uname -m)"
  if [[ "${FORCE}" -eq 1 ]]; then
    echo "警告: 当前架构为 ${arch}，已使用 --force 继续。"
    return 0
  fi
  die "当前架构为 ${arch}，本安装包支持 x86_64/amd64 与 aarch64/arm64。如需在其他架构上测试，请加上 --force。"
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

check_binary_arch() {
  local host bin
  host="$(host_arch)"
  # 其他架构只有加 --force 才会走到这里，没有可比对的目标。
  if [[ -z "${host}" ]]; then
    return 0
  fi
  bin="$(binary_arch "${BIN_SRC}")"
  if [[ "${bin}" == "unknown" ]]; then
    die "${BIN_SRC} 不是可识别的 Linux amd64/arm64 可执行文件，未做任何修改。"
  fi
  if [[ "${bin}" != "${host}" ]]; then
    die "二进制架构为 ${bin}，与本机架构 ${host} 不匹配，未做任何修改。请改用 CampusGuard-linux-${host}.tar.gz。"
  fi
}

locate_files() {
  local arch
  local -a arches candidates
  arch="$(host_arch)"
  if [[ -n "${arch}" ]]; then
    arches=("${arch}")
  else
    arches=(arm64 amd64)
  fi
  candidates=("${SCRIPT_DIR}/campusguard")
  for arch in "${arches[@]}"; do
    candidates+=(
      "${SCRIPT_DIR}/campusguard-linux-${arch}"
      "${SCRIPT_DIR}/../release/campusguard-linux-${arch}"
      "${SCRIPT_DIR}/release/campusguard-linux-${arch}"
    )
  done
  candidates+=("${SCRIPT_DIR}/../release/campusguard" "${SCRIPT_DIR}/release/campusguard")
  BIN_SRC="$(find_first "${candidates[@]}")" ||
    die "未找到适用于本机的 campusguard 二进制（相对于 ${SCRIPT_DIR}）。仓库内请先执行: bash linux-arm64/scripts/build-all.sh"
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
  check_binary_arch

  echo "使用二进制: ${BIN_SRC}"
  echo "使用服务单元: ${SERVICE_SRC}"
  echo "使用示例配置: ${CONFIG_SRC}"

  ensure_user
  ensure_dirs
  install_config

  install -m 0755 "${BIN_SRC}" "${BIN_DST}"
  install -m 0644 "${SERVICE_SRC}" "${SERVICE_DST}"

  systemctl daemon-reload
  systemctl enable "${SERVICE_NAME}"
  # enable --now 不会重启已在运行的服务；升级后必须 restart 才能加载新二进制。
  systemctl restart "${SERVICE_NAME}"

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

main() {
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
}

# 被 source 时只加载函数，供测试使用。
if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  main "$@"
fi
