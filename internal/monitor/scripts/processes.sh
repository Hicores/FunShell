LC_ALL=C
export LC_ALL
echo __INTERVAL_CPU__
if command -v top >/dev/null 2>&1; then
    top -b -n 2 -d 1.0 2>/dev/null | awk '
        /^top -/ { sample++; next }
        sample < 2 { next }
        /^[[:space:]]*[0-9]+[[:space:]]/ {
            cpu = $9; gsub(/,/, ".", cpu)
            if (cpu != "") print $1, cpu
        }'
fi
echo __PROCESSES__
ps -eo pid=,user=,rss=,pcpu=,comm=,args= --sort=-pcpu 2>/dev/null
