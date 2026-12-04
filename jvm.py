"""本机 Java 进程内存与启动参数。"""
import os
import re

HOST_MIB = os.sysconf("SC_PHYS_PAGES") * os.sysconf("SC_PAGE_SIZE") // 2**20
HEAP_LINE = re.compile(r"^([ \t]*)-Xm([sx])(\d+)([MmGg])([ \t]*(?:#[^\n]*)?)$", re.M)
FIELDS = {"s": "initialMiB", "x": "maxMiB"}


def heap_values(text):
    values = {}
    for line in text.splitlines():
        if not re.search(r"-Xm[sx]", line.partition("#")[0]):
            continue
        match = HEAP_LINE.fullmatch(line)
        if not match or FIELDS[match[2]] in values:
            raise ValueError("请将 -Xms 和 -Xmx 各写一行，单位使用 M 或 G")
        values[FIELDS[match[2]]] = int(match[3]) * (1024 if match[4].upper() == "G" else 1)
    if len(values) != 2:
        raise ValueError("启动文件缺少 -Xms 或 -Xmx")
    return values


def checked_heap(values):
    if not isinstance(values, dict) or any(type(values.get(field)) is not int for field in FIELDS.values()):
        raise ValueError("内存大小须能精确换算为整数 MiB")
    if not 1 <= values["initialMiB"] <= values["maxMiB"] <= HOST_MIB:
        raise ValueError(f"初始内存须大于零且不超过上限，上限不能超过本机的 {HOST_MIB / 1024:g} GiB")
    return {field: values[field] for field in FIELDS.values()}


def replace_heap(text, values):
    heap_values(text)
    checked_heap(values)
    def replace(match):
        mib = values[FIELDS[match[2]]]
        size = f"{mib // 1024}G" if mib % 1024 == 0 else f"{mib}M"
        return f"{match[1]}-Xm{match[2]}{size}{match[5]}"
    return HEAP_LINE.sub(replace, text)
