#!/usr/bin/env python3
# Stand-in for the claude CLI: prints a saved worker reply, calls no model.
import json, os, sys
if "--version" in sys.argv:
    print("2.1.358 (Claude Code)"); sys.exit(0)
reply = open(os.environ["FAKE_REPLY"]).read()
if "text" == sys.argv[sys.argv.index("--output-format") + 1]:
    print(reply)
else:
    print(json.dumps({"type": "result", "subtype": "success", "is_error": False, "result": reply,
                      "usage": {"output_tokens": 1}, "modelUsage": {}}))
