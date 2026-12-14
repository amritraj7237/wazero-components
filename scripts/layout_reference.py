"""Generate memory32 layout cases from the upstream Canonical ABI definitions."""

import argparse
import ast
from dataclasses import make_dataclass
import json
import math
from pathlib import Path
import re
from types import SimpleNamespace


KINDS = ["bool", "s8", "u8", "s16", "u16", "s32", "u32", "s64", "u64",
         "f32", "f64", "char", "string"]
FUNCTIONS = {
    "despecialize", "align_to", "alignment", "alignment_list", "alignment_record",
    "alignment_variant", "alignment_flags", "max_case_alignment", "discriminant_type",
    "elem_size", "elem_size_list", "elem_size_record", "elem_size_variant",
    "elem_size_flags", "flatten_type", "flatten_record", "flatten_list",
    "flatten_variant", "join",
}


def load_reference(path):
    definitions = {}
    for block in re.findall(r"```python\s*\n(.*?)```", path.read_text(encoding="utf-8"), re.S):
        candidates = set(re.findall(r"^def (\w+)\(", block, re.M)) & FUNCTIONS
        if not candidates:
            continue
        tree = ast.parse(block, filename=str(path))
        for node in tree.body:
            if isinstance(node, ast.FunctionDef) and node.name in candidates:
                definitions[node.name] = node
    if FUNCTIONS - definitions.keys():
        raise ValueError(f"Missing reference functions: {FUNCTIONS - definitions.keys()}")
    layouts = {"List": ["t", "length"], "Record": ["fields"], "Field": ["label", "t"],
               "Variant": ["cases"], "Tuple": ["types"], "Enum": ["labels"],
               "Option": ["t"], "Result": ["ok", "err"], "Flags": ["labels"],
               "Case": ["label", "t"], "Map": ["k", "v"], "Union": ["cases"]}
    dummies = [kind.capitalize() for kind in KINDS] + [
        "ErrorContext", "Own", "Borrow", "Stream", "Future"]
    for kind in dummies:
        layouts[kind] = []
    env = {name + "Type": make_dataclass(name + "Type", fields)
           for name, fields in layouts.items()}
    env["math"] = math
    tree = ast.Module(body=list(definitions.values()), type_ignores=[])
    exec(compile(tree, str(path), "exec"), env)
    return env


def value_type(shape, env):
    if isinstance(shape, str):
        return env[shape.capitalize() + "Type"]()
    name, *args = shape
    if name == "list":
        return env["ListType"](value_type(args[0], env), None)
    if name in ("option", "result", "tuple"):
        payloads = [value_type(t, env) if t is not None else None for t in args]
        return env[name.capitalize() + "Type"](
            *([payloads] if name == "tuple" else payloads))
    if name in ("flags", "enum"):
        return env[name.capitalize() + "Type"]([f"item-{i}" for i in range(args[0])])
    field, fields = ("FieldType", "RecordType") if name == "record" else ("CaseType", "VariantType")
    return env[fields]([env[field](f"field-{i}", value_type(t, env) if t is not None else None)
                        for i, t in enumerate(args)])


def cases():
    yield from KINDS
    for index, primitive in enumerate(KINDS):
        yield ["list", primitive]
        yield ["option", primitive]
        for other in KINDS[index:index + 3]:
            yield ["record", "u8", primitive, other, "u16"]
            yield ["tuple", primitive, ["option", other]]
            yield ["variant", None, primitive, other]
            yield ["result", primitive, ["list", other]]
    for size in (1, 8, 9, 16, 17, 32):
        yield ["flags", size]
    for size in (1, 255, 256, 257):
        yield ["enum", size]
    yield ["list", ["record", "u64", ["option", "string"]]]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("spec", type=Path)
    parser.add_argument("output", type=Path)
    options = parser.parse_args()
    env = load_reference(options.spec)
    memory = SimpleNamespace(ptr_size=lambda: 4, ptr_type=lambda: "i32")
    cx = SimpleNamespace(opts=SimpleNamespace(memory=memory))
    records = []
    for shape in cases():
        value = value_type(shape, env)
        records.append(dict(
            kind=shape,
            size=env["elem_size"](cx, value),
            align=env["alignment"](cx, value),
            flat=env["flatten_type"](cx, value),
        ))
    text = "[\n" + ",\n".join("  " + json.dumps(x, ensure_ascii=False) for x in records) + "\n]\n"
    options.output.write_text(text, encoding="utf-8", newline="\n")


if __name__ == "__main__":
    main()
