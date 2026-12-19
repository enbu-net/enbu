"""Small-file, fsync and sequential write benchmark for CI runner disks.

Usage: python disk_bench.py <directory> <label>
Prints one JSON line and appends a Markdown row to $GITHUB_STEP_SUMMARY.
"""
import json
import os
import shutil
import sys
import time


def timed(fn):
    s = time.perf_counter()
    fn()
    return time.perf_counter() - s


def main():
    root = os.path.join(sys.argv[1], "pybench")
    label = sys.argv[2]
    shutil.rmtree(root, ignore_errors=True)
    os.makedirs(root)
    payload = os.urandom(4096)
    n_dirs, per_dir = 100, 100  # 10,000 files of 4 KiB
    paths = [os.path.join(root, f"d{d:03}", f"f{f:03}") for d in range(n_dirs) for f in range(per_dir)]

    def create():
        for d in range(n_dirs):
            os.mkdir(os.path.join(root, f"d{d:03}"))
        for p in paths:
            with open(p, "wb") as fh:
                fh.write(payload)

    def read():
        for p in paths:
            with open(p, "rb") as fh:
                fh.read()

    def stat():
        for p in paths:
            os.stat(p)

    def delete():
        shutil.rmtree(root)

    r = {"label": label}
    r["create_10k_s"] = round(timed(create), 2)
    r["read_10k_s"] = round(timed(read), 2)
    r["stat_10k_s"] = round(timed(stat), 2)
    r["delete_10k_s"] = round(timed(delete), 2)
    os.makedirs(root)

    f = os.path.join(root, "fsync.bin")
    n = 300
    with open(f, "wb") as fh:
        s = time.perf_counter()
        for _ in range(n):
            fh.write(payload)
            fh.flush()
            os.fsync(fh.fileno())
        r["fsync_ms"] = round((time.perf_counter() - s) / n * 1000, 3)
    if sys.platform == "darwin":
        import fcntl
        with open(f, "ab") as fh:
            s = time.perf_counter()
            for _ in range(n):
                fh.write(payload)
                fh.flush()
                fcntl.fcntl(fh.fileno(), fcntl.F_FULLFSYNC)
            r["full_fsync_ms"] = round((time.perf_counter() - s) / n * 1000, 3)

    big = os.path.join(root, "seq.bin")
    chunk = os.urandom(1 << 20)
    with open(big, "wb") as fh:
        s = time.perf_counter()
        for _ in range(1024):
            fh.write(chunk)
        fh.flush()
        os.fsync(fh.fileno())
        if sys.platform == "darwin":
            import fcntl
            fcntl.fcntl(fh.fileno(), fcntl.F_FULLFSYNC)
        r["seq_write_1g_mbps"] = round(1024 / (time.perf_counter() - s), 1)
    shutil.rmtree(root, ignore_errors=True)

    print(json.dumps(r))
    summary = os.environ.get("GITHUB_STEP_SUMMARY")
    if summary:
        with open(summary, "a", encoding="utf-8") as fh:
            fh.write("PYBENCH " + json.dumps(r) + "\n\n")


if __name__ == "__main__":
    main()
