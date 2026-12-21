# Candidate Hermes source QA integration

This is a reviewable contract, not a live worker patch. It does not install
itself, edit task state, issue gates, access SSH credentials or accept a shell
command from a task. The existing worker allowlist and all approval conditions
must remain intact.

A future operator-reviewed integration may register the exact task type
engineering.arm_cluster.source_qa with the single effect
arm_cluster.source_qa.run, bind a reviewed source SHA, and provide a fixed
isolated non-root runner. The independent operator owns the short-lived
task-specific approval gate; an agent must not create its own gate. The
previous parked broad task is not compatible with this contract. A new task
requires review and the actual registered handler; merely changing its status
or removing restrictions does not constitute approval.

The runner must be restricted to reviewed source, a disposable QA environment
without live credentials or device routes, fixed commands, bounded runtime
and structured evidence. It must not perform blocked live hub provisioning,
device enrollment, STB writes, production changes or shell dispatch. No
adapter or gate issuer is installed by this repository. This integration
requires a separate operator review and regression tests on a disposable
worker before registration.

Tests: python3 -m unittest discover -s integrations/hermes -v
