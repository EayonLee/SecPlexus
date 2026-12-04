#!/usr/bin/env python3
"""Validate actual published fixtures against the compiled OCSF 1.10.0 schema."""

import argparse
import json
import subprocess
from collections import Counter
from pathlib import Path

from jsonschema import Draft202012Validator


TYPES = {
    "integer_t": "integer", "long_t": "integer", "float_t": "number", "string_t": "string",
    "boolean_t": "boolean", "json_t": "object", "object_t": "object",
}
def object_schema(definition, types):
    attributes = definition["attributes"]
    properties = {}
    required = []
    for name, rule in attributes.items():
        scalar = rule["type"]
        while parent := types.get(scalar, {}).get("type"):
            scalar = parent
        if target := rule.get("object_type"):
            shape = {"$ref": f"#/$defs/{target}"}
        else:
            shape = {"type": TYPES[scalar]}
        if "enum" in rule and scalar in ("integer_t", "long_t"):
            shape["enum"] = sorted(map(int, rule["enum"]))
        elif "enum" in rule and scalar == "string_t":
            shape["enum"] = list(rule["enum"])
        if rule.get("is_array", False):
            shape = {"type": "array", "items": shape}
        properties[name] = shape
        if rule.get("requirement") == "required" and not rule.get("profiles"):
            required.append(name)
    groups = [{"anyOf" if mode == "at_least_one" else "oneOf": [{"required": [p]} for p in paths]}
              for mode, paths in definition.get("constraints", {}).items() if mode in ("at_least_one", "just_one")]
    return {"type": "object", "properties": properties, "required": required, "additionalProperties": False,
            **({"allOf": groups} if groups else {})}


def run_builtin_corpus(binary):
    """Run every installed rule's samples, plus golden fixtures in rule-owned folders."""
    rules_root = Path(__file__).resolve().parent.parent / "parsing_rules"
    rules = json.loads((rules_root / "builtin.json").read_text())
    sample_sets = [{rules_root / sample for sample in rule["samples"]} for rule in rules]
    directories = [{sample.parent for sample in samples} for samples in sample_sets]
    owners = Counter(directory for rule_directories in directories for directory in rule_directories)
    for rule, samples, rule_directories in zip(rules, sample_sets, directories):
        for directory in rule_directories:
            if owners[directory] == 1:
                samples.update(directory.glob("*.input.log"))
        paths = sorted(samples)
        for start in range(0, len(paths), 50):
            batch = paths[start:start + 50]
            run = subprocess.run(
                [binary, "check-rule", "--received-at-ms", "1787000000000", "--builtin", rule["id"], *batch],
                check=False,
                text=True,
                stdout=subprocess.PIPE,
            )
            if run.returncode:
                raise SystemExit(f"Built-in rule {rule['id']} failed its sample corpus:\n{run.stdout}")
            results = json.loads(run.stdout)
            for path, sample in zip(batch, results, strict=True):
                if not sample["events"]:
                    raise SystemExit(f"Built-in rule {rule['id']}: {path.relative_to(rules_root)} produced no event")
                yield from sample["events"]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("compiled_schema", type=Path)
    parser.add_argument("corpus", type=Path, nargs="?")
    parser.add_argument("--ingest", type=Path, metavar="BINARY")
    args = parser.parse_args()
    if bool(args.corpus) == bool(args.ingest):
        parser.error("Provide a corpus file or an Ingest binary")
    upstream = json.loads(args.compiled_schema.read_text())
    contract = json.loads(Path(__file__).with_name("event-contract.json").read_text())
    if (upstream["version"], upstream["compile_version"]) != (contract["upstream"]["version"], 1):
        parser.error("The validator requires the pinned OCSF input")

    types = upstream["dictionary"]["types"]["attributes"]
    definitions = {name: object_schema(value, types) for name, value in upstream["objects"].items()}
    # Strip the namespace once. A key such as "parse.outcome" is literal within spx.
    fields = {
        name.removeprefix("metadata.spx."): field
        for name, field in contract["extensions"].items()
        if name.startswith("metadata.spx.")
    }
    definitions["metadata"]["properties"]["spx"] = {
        "type": "object",
        "additionalProperties": False,
        "properties": {name: {"type": field["json_type"]} for name, field in fields.items()},
        "required": [name for name, field in fields.items() if field.get("required")],
    }
    definitions["metadata"]["required"].append("spx")
    classes = {value["uid"]: value for value in upstream["classes"].values() if "uid" in value}
    classes[0] = upstream["classes"]["base_event"]
    events = run_builtin_corpus(args.ingest.resolve()) if args.ingest else json.loads(args.corpus.read_text())
    total = 0
    for event in events:
        total += 1
        number = event["class_uid"]
        document = object_schema(classes[number], types)
        schema = document | {"$defs": definitions}
        active_profiles = set(event["metadata"].get("profiles", []))
        for name, rule in classes[number]["attributes"].items():
            profiles = set(rule.get("profiles") or [])
            if profiles and name in event and not active_profiles.intersection(profiles):
                parser.exit(1, f"OCSF class {number}: missing profile for {name}\n")
            if rule.get("requirement") == "required" and active_profiles.intersection(profiles):
                schema["required"].append(name)
        problems = list(Draft202012Validator(schema).iter_errors(event))
        if problems:
            for issue in problems:
                print(f"OCSF class {number} {issue.json_path}: {issue.message}")
            parser.exit(1)
    if not total:
        parser.exit(1, "The corpus did not produce any published events\n")
    print(f"Validated {total} published events with the pinned OCSF schema")


if __name__ == "__main__":
    main()
