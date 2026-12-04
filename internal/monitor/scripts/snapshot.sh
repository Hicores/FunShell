LC_ALL=C
export LC_ALL
echo __UPTIME__; cat /proc/uptime 2>/dev/null
echo __LOAD__; cat /proc/loadavg 2>/dev/null
echo __CPU_A__; head -n 1 /proc/stat 2>/dev/null
echo __NET_TIME_A__; cat /proc/uptime 2>/dev/null
echo __NET_A__; cat /proc/net/dev 2>/dev/null
sleep 0.2
echo __CPU_B__; head -n 1 /proc/stat 2>/dev/null
echo __NET_TIME_B__; cat /proc/uptime 2>/dev/null
echo __NET_B__; cat /proc/net/dev 2>/dev/null
echo __ROUTE4__; awk '$2 == "00000000" && $8 == "00000000"' /proc/net/route 2>/dev/null
echo __ROUTE6__; awk '$2 == "00" && $4 == "00"' /proc/net/ipv6_route 2>/dev/null
echo __MEM__; cat /proc/meminfo 2>/dev/null
echo __DF__; df -P -B1 2>/dev/null || df -P -k 2>/dev/null
echo __PROC__
if command -v top >/dev/null 2>&1; then
    proc_top=$(top -b -n 2 -d 1.0 -o %CPU 2>/dev/null | awk '
        function memory_kib(value, suffix, amount) {
            value = tolower(value)
            suffix = substr(value, length(value), 1)
            amount = value + 0
            if (suffix == "p") return amount * 1024 * 1024 * 1024 * 1024
            if (suffix == "t") return amount * 1024 * 1024 * 1024
            if (suffix == "g") return amount * 1024 * 1024
            if (suffix == "m") return amount * 1024
            return amount
        }
        function remember_memory(row, value, i, smallest) {
            if (memory_count < 20) {
                memory_count++
                memory_rows[memory_count] = row
                memory_values[memory_count] = value
                return
            }
            smallest = 1
            for (i = 2; i <= memory_count; i++) {
                if (memory_values[i] < memory_values[smallest]) smallest = i
            }
            if (value > memory_values[smallest]) {
                memory_rows[smallest] = row
                memory_values[smallest] = value
            }
        }
        /^top -/ { sample++; next }
        sample < 2 { next }
        /^%?Cpu/ && !cpu_seen {
            idle = $8; gsub(/,/, ".", idle)
            wait = $10; gsub(/,/, ".", wait)
            if (idle != "" && wait != "") {
                cpu = 100 - idle - wait
                if (cpu < 0) cpu = 0
                if (cpu > 100) cpu = 100
                printf "__TOP_CPU__ %.1f\n", cpu
                cpu_seen = 1
            }
            next
        }
        /^[[:space:]]*[0-9]+[[:space:]]/ {
            command = $12
            for (i = 13; i <= NF; i++) command = command " " $i
            res = memory_kib($6)
            cpu = $9; gsub(/,/, ".", cpu)
            if (res != "" && cpu != "") {
                row = $1 " " $2 " " sprintf("%.0f", res) " " cpu " " $12 " " command
                if (cpu_count < 20) print row
                cpu_count++
                remember_memory(row, res)
            }
        }
        END {
            for (output = 1; output <= memory_count; output++) {
                largest = 1
                for (i = 2; i <= memory_count; i++) {
                    if (memory_values[i] > memory_values[largest]) largest = i
                }
                print memory_rows[largest]
                memory_values[largest] = -1
            }
        }')
    if [ -n "$proc_top" ]; then printf '%s\n' "$proc_top"; else
        ps -eo pid=,user=,rss=,pcpu=,comm=,args= --sort=-pcpu 2>/dev/null | head -n 21
    fi
else
    ps -eo pid=,user=,rss=,pcpu=,comm=,args= --sort=-pcpu 2>/dev/null | head -n 21
fi
