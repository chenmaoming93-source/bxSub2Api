#!/usr/bin/env python3
"""Minimal body-file example for the SingGuard request extractor."""

from __future__ import annotations

import argparse
import json


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--body-file", required=True)
    parser.add_argument("--output-format", choices=("text", "json_string", "json_array"), default="text")
    args = parser.parse_args()

    with open(args.body_file, "r", encoding="utf-8", errors="replace") as handle:
        text = handle.read()

    if args.output_format == "json_string":
        print(json.dumps({"text": text}, ensure_ascii=False))
    elif args.output_format == "json_array":
        print(json.dumps([text], ensure_ascii=False))
    else:
        print(text)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
