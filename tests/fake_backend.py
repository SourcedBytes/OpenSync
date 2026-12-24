"""Stand-in agent CLI for tests. Behaviour comes from argv[1]:
done | limit | authfail | nostatus | sleep | noread | orphan | json | jsonlist | longmention | echo-args | cite
(cite writes FAKE_WRITE, if set, in the working folder, then reports DONE with FAKE_CITES as its EVIDENCE)
(model-file writes the --model value to model.txt and appends the prompt to prompts.txt, then reports DONE)
(classify prints FAKE_CLASSIFY, then STATUS: DONE; it fails like a limit when FAKE_CLASSIFY is "limit")
(echo-args also prints the OR_TEST_* environment variables on an "ENV" line)
"""
import json
import os
import sys
import time

mode = sys.argv[1] if len(sys.argv) > 1 else "done"
prompt = sys.stdin.read() if mode != "noread" and not sys.stdin.isatty() else ""

if mode == "done":
    print("did the work\nSTATUS: DONE\nEVIDENCE: none\nASSUMPTIONS: none\nBLOCKERS: none")
    print("tokens used: 1,234")
elif mode == "cite":
    if os.environ.get("FAKE_WRITE"):
        with open(os.environ["FAKE_WRITE"], "w") as f:
            f.write("one\ntwo\nthree\n")
    print("did the work\nSTATUS: DONE\nEVIDENCE: " + os.environ.get("FAKE_CITES", "none") + "\nASSUMPTIONS: none\nBLOCKERS: none")
elif mode == "model-file":
    args = sys.argv[2:]
    model = args[args.index("--model") + 1] if "--model" in args else ""
    with open("model.txt", "w") as f:
        f.write(model)
    with open("prompts.txt", "a") as f:
        f.write(prompt + "\n=====\n")
    print("changed model.txt\nSTATUS: DONE\nEVIDENCE: none\nASSUMPTIONS: none\nBLOCKERS: none")
elif mode == "classify":
    reply = os.environ.get("FAKE_CLASSIFY", "")
    if reply == "limit":
        print("Error: You've hit your usage limit.", file=sys.stderr)
        sys.exit(1)
    print(reply)
    print("STATUS: DONE")
elif mode == "limit":
    print("Error: You've hit your usage limit. Try again in 3 hours.", file=sys.stderr)
    sys.exit(1)
elif mode == "authfail":
    print("Failed to authenticate: this login reached its time limit. Run `claude auth login` to sign in again")
    sys.exit(1)
elif mode == "nostatus":
    print("I did something but forgot the report")
elif mode == "sleep":
    time.sleep(30)
elif mode == "noread":
    time.sleep(30)
elif mode == "orphan":
    import subprocess, tempfile
    # A leftover child that keeps our stdout open, and a last line with no newline.
    subprocess.Popen([sys.executable, "-c", "import time; time.sleep(6)"],
                     stdout=sys.stdout.fileno(), cwd=tempfile.gettempdir())
    sys.stdout.write("did it" + chr(10) + "STATUS: DONE")
    sys.stdout.flush()
elif mode == "leftover":
    import os, subprocess
    # A detached-from-stdout grandchild that writes a marker file if it survives 3s.
    marker = os.environ["FAKE_MARKER"]
    subprocess.Popen([sys.executable, "-c",
                      "import sys, time; time.sleep(3); open(sys.argv[1], 'w').close()", marker],
                     stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    print("STATUS: DONE")
elif mode == "jsonlist":
    print("[]")
elif mode == "longmention":
    print("I looked at how the usage limit is handled. " + "Details follow. " * 30)
elif mode == "json":
    print(json.dumps({"result": "ok\n**STATUS:** DONE", "is_error": False,
                      "usage": {"input_tokens": 10, "output_tokens": 5}, "total_cost_usd": 0.01}))
elif mode == "echo-args":
    print(json.dumps(sys.argv[2:]))
    print("ENV", json.dumps({k: v for k, v in sorted(os.environ.items()) if k.startswith("OR_TEST_")}))
    print("STATUS: DONE")
    print("PROMPT-BYTES", len(prompt))
