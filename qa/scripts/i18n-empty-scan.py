# Scan internal/server/web/index.html for [data-i18n] elements whose default
# (Chinese) inner text is empty. captureI18NSource() records textContent as the
# zh-CN source, so an empty element renders blank in Chinese even when en/ja
# dictionary entries exist. Usage: python qa/scripts/i18n-empty-scan.py
import io
import re
import sys

src = io.open("internal/server/web/index.html", encoding="utf-8").read()
bad = 0
for m in re.finditer(r'<(\w+)[^>]*data-i18n="([^"]+)"[^>]*>(.*?)</\1>', src, re.S):
    inner = m.group(3).strip()
    if inner == "" or inner.startswith("<"):
        bad += 1
        line = src[: m.start()].count("\n") + 1
        print("%d: <%s data-i18n=%r> inner=%r" % (line, m.group(1), m.group(2)[:60], inner[:40]))
print("empty-data-i18n:", bad)
sys.exit(1 if bad else 0)
