#!/usr/bin/env python3
"""Minimal custom-argument example for the SingGuard request extractor."""

from __future__ import annotations

import argparse
import json


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--body", required=True)
    parser.add_argument("--output-format", choices=("text", "json_string", "json_array"), default="text")
    args = parser.parse_args()

    text = args.body
    if args.output_format == "json_string":
        print(json.dumps({"text": text}, ensure_ascii=False))
    elif args.output_format == "json_array":
        print(json.dumps([text], ensure_ascii=False))
    else:
        print(text)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
