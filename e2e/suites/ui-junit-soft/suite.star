load("@babelsuite/runtime", "test")

report = test.run(
    name="report",
    image="busybox:latest",
    commands=["echo UI-JUNIT-SOFT no report written"],
) \
  .export("reports/junit.xml", name="go-tests", format="junit", on="always", enforce=False)
