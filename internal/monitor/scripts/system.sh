LC_ALL=C
export LC_ALL
echo __SYSTEM__
printf 'os='; (awk -F= '/^PRETTY_NAME=/{gsub(/^"|"$/,"",$2);print $2}' /etc/os-release 2>/dev/null || uname -s)
printf 'kernel='; uname -s 2>/dev/null
printf 'kernel_version='; uname -r 2>/dev/null
printf 'architecture='; uname -m 2>/dev/null
printf 'hostname='; hostname 2>/dev/null
printf 'cpu_model='; awk -F: '/model name|Hardware/{gsub(/^ +/,"",$2);print $2;exit}' /proc/cpuinfo 2>/dev/null
printf 'cpu_cores='; (grep -c '^processor' /proc/cpuinfo 2>/dev/null || echo 0)
printf 'cpu_mhz='; awk -F: '/cpu MHz/{gsub(/^ +/,"",$2);print $2;exit}' /proc/cpuinfo 2>/dev/null
printf 'cache='; awk -F: '/cache size/{gsub(/^ +/,"",$2);print $2;exit}' /proc/cpuinfo 2>/dev/null
