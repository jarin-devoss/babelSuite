load("@babelsuite/runtime", "test")

report = test.run(
    name="report",
    image="busybox:latest",
    file="ctrf.sh",
) \
  .export("reports/ctrf.json", name="ctrf-tests", format="ctrf", on="always")
