import json
from pathlib import Path
import re
import sys
from xml.etree import ElementTree


def retain(root, path, schema):
    for cell in root.iter():
        attrs = {key: value for key, value in cell.attrib.items()
                 if key in ("id", "ref") and value.isdecimal()}
        if cell.tag in ("node", "schema"):
            attrs.update({key: value for key, value in cell.attrib.items()
                          if key in ("schema", "name") and value == schema})
        if cell.tag in ("duration", "frame-duration", "hitch-duration") and re.fullmatch(
                r"\d+(?:\.\d+)?\s*(ns|µs|us|ms|s)", cell.get("fmt", "")):
            attrs["fmt"] = cell.get("fmt")
        if cell.tag not in ("pid", "duration", "frame-duration", "hitch-duration") or not re.fullmatch(
                r"\d+(?:\.\d+)?(?:\s*(?:ns|µs|us|ms|s))?", (cell.text or "").strip()):
            cell.text = None
        cell.attrib = attrs
        cell.tail = None
    ElementTree.ElementTree(root).write(path, encoding="utf-8")


def parse(root, schema, pid):
    nodes = list(root.iter("node"))
    if len(nodes) != 1:
        raise ValueError("expected one table")
    table = nodes[0]
    names = [entry.get("name") for entry in table.findall("schema")]
    if (names or [table.get("schema")]) != [schema]:
        raise ValueError("wrong schema")
    index = {}
    for entry in root.iter():
        key = entry.get("id")
        if key is not None:
            if key in index:
                raise ValueError("duplicate cell")
            index[key] = entry

    def resolve(cell):
        visited = set()
        while "ref" in cell.attrib:
            key = cell.get("ref")
            if key in visited or key not in index or index[key].tag != cell.tag:
                raise ValueError("invalid reference")
            visited.add(key)
            cell = index[key]
        return cell

    durations = []
    for row in table:
        if row.tag == "schema":
            continue
        if row.tag != "row":
            raise ValueError("unrecognized table data")
        fields = [resolve(cell) for cell in row]
        owners = [cell for cell in fields if cell.tag == "pid"]
        for process in fields:
            if process.tag == "process":
                owners.extend(resolve(cell) for cell in process.iter("pid"))
        if len(owners) != 1 or int(owners[0].text) != pid:
            raise ValueError("wrong frame owner")
        duration, = [cell for cell in fields if cell.tag in ("duration", "hitch-duration", "frame-duration")]
        value = (duration.text or "").strip()
        if value.isdecimal():
            milliseconds = int(value) / 1_000_000
        else:
            match = re.fullmatch(r"(\d+(?:\.\d+)?)\s*(ns|µs|us|ms|s)", duration.get("fmt") or value)
            if not match:
                raise ValueError("missing duration")
            milliseconds = float(match[1]) * {"ns": 1e-6, "µs": .001, "us": .001, "ms": 1, "s": 1000}[match[2]]
        if milliseconds <= 0:
            raise ValueError("invalid duration")
        durations.append(milliseconds)
    return durations


if __name__ == "__main__":
    document = ElementTree.parse(sys.stdin.buffer).getroot()
    try:
        print(json.dumps(parse(document, sys.argv[1], int(sys.argv[2])), allow_nan=False))
    finally:
        if len(sys.argv) == 4:
            retain(document, Path(sys.argv[3]), sys.argv[1])
