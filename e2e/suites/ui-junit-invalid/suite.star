load("@babelsuite/runtime", "test")

report = test.run(
    name="report",
    image="busybox:latest",
    file="invalid.sh",
) \
  .export("reports/junit.xml", name="go-tests", format="junit", on="always")
