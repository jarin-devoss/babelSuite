load("@babelsuite/runtime", "test")

report = test.run(
    name="report",
    image="busybox:latest",
    file="empty.sh",
) \
  .export("reports/junit.xml", name="go-tests", format="junit", on="always")
