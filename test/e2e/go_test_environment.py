"""Keep the checkout and Go caches in place. Own the temporary Go test projects."""

import os
import subprocess
import sys

from fixture_environment import leased_session


if __name__ == "__main__":
    root, lease = leased_session(go_tests=True)
    # testing.T.TempDir prefers GOTMPDIR, while CLI fixtures use TMPDIR. A timeout
    # can exit the test binary before either gets to run its cleanup.
    env = {**os.environ, "TMPDIR": str(root), "GOTMPDIR": str(root)}
    result = subprocess.run(sys.argv[1:], env=env, pass_fds=(lease,))
    raise SystemExit(128 - result.returncode if result.returncode < 0 else result.returncode)
