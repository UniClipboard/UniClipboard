"""Replay one architecture sample with its owning suite. See README.md."""
import argparse
from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from run import main as dispatch
from scenarios import LABS, LOCAL


def main():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("sample", choices=[*LOCAL, *LABS])
    parser.add_argument("--lab-ready", action="store_true", help="confirm authorized reserved disposable lab")
    args = parser.parse_args()
    return dispatch(["run", "sample", args.sample] + (["--lab-ready"] if args.lab_ready else []))


if __name__ == "__main__":
    sys.exit(main())
