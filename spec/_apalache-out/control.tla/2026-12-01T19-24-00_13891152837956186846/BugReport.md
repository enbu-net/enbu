<!-- Thank you for filing a report! Please ensure you have filled out all -->
<!-- sections, as it help us to address the problem effectively. -->

<!-- NOTE: Please try to ensure the bug can be produced on the latest release of -->
<!-- Apalache. See https://github.com/apalache-mc/apalache/releases -->

## Impact

<!-- Whether this is blocking your work or whether you are able to proceed using -->
<!-- workarounds or alternative approaches. -->

## Input specification

<!-- TLA+ specification not found. -->

## The command line parameters used to run the tool

```
--init=init --next=step --inv=revokedAddsNothing --length=3
```

## Expected behavior

<!-- What did you expect to see? -->

## Log files

<details>

```
2026-12-01T19:24:00,678 [main] INFO  a.f.a.t.Tool\$ - # APALACHE version: 0.63.0 | build: 67b8ec6
2026-12-01T19:24:00,689 [main] INFO  a.f.a.t.t.o.CheckCmd - Tuning: 
2026-12-01T19:24:00,936 [main] INFO  a.f.a.i.p.PassChainExecutor - PASS #0: SanyParser
2026-12-01T19:24:00,942 [main] ERROR a.f.a.t.Tool\$ - Unhandled exception
java.nio.file.NoSuchFileException: control.tla
	at java.base/sun.nio.fs.UnixException.translateToIOException(UnixException.java:92)
	at java.base/sun.nio.fs.UnixException.rethrowAsIOException(UnixException.java:106)
	at java.base/sun.nio.fs.UnixException.rethrowAsIOException(UnixException.java:111)
	at java.base/sun.nio.fs.UnixFileAttributeViews\$Basic.readAttributes(UnixFileAttributeViews.java:55)
	at java.base/sun.nio.fs.UnixFileSystemProvider.readAttributes(UnixFileSystemProvider.java:171)
	at java.base/sun.nio.fs.LinuxFileSystemProvider.readAttributes(LinuxFileSystemProvider.java:99)
	at java.base/java.nio.file.Files.readAttributes(Files.java:1854)
	at java.base/java.nio.file.Files.size(Files.java:2463)
	at at.forsyte.apalache.tla.imp.SanyImporter.loadFromFile(SanyImporter.scala:98)
	at at.forsyte.apalache.tla.passes.imp.SanyParserPassImpl.loadFromTlaFile(SanyParserPassImpl.scala:83)
	at at.forsyte.apalache.tla.passes.imp.SanyParserPassImpl.\$anonfun\$loadFromTlaSource\$1(SanyParserPassImpl.scala:96)
	at at.forsyte.apalache.tla.passes.imp.SanyParserPassImpl.parseSource(SanyParserPassImpl.scala:141)
	at at.forsyte.apalache.tla.passes.imp.SanyParserPassImpl.execute(SanyParserPassImpl.scala:123)
	at at.forsyte.apalache.infra.passes.PassChainExecutor.exec(PassChainExecutor.scala:70)
	at at.forsyte.apalache.infra.passes.PassChainExecutor.\$anonfun\$runPassOnModule\$3(PassChainExecutor.scala:59)
	at scala.util.Either.flatMap(Either.scala:360)
	at at.forsyte.apalache.infra.passes.PassChainExecutor.\$anonfun\$runPassOnModule\$1(PassChainExecutor.scala:57)
	at scala.collection.LinearSeqOps.foldLeft(LinearSeq.scala:183)
	at scala.collection.LinearSeqOps.foldLeft\$(LinearSeq.scala:179)
	at scala.collection.immutable.List.foldLeft(List.scala:79)
	at at.forsyte.apalache.infra.passes.PassChainExecutor.runOnPasses(PassChainExecutor.scala:50)
	at at.forsyte.apalache.infra.passes.PassChainExecutor.run(PassChainExecutor.scala:41)
	at at.forsyte.apalache.tla.tooling.opt.CheckCmd.\$anonfun\$run\$1(CheckCmd.scala:195)
	at at.forsyte.apalache.tla.tooling.opt.ApalacheCommand.runWithOptions(ApalacheCommand.scala:190)
	at at.forsyte.apalache.tla.tooling.opt.CheckCmd.run(CheckCmd.scala:191)
	at at.forsyte.apalache.tla.Tool\$.runCommand(Tool.scala:169)
	at at.forsyte.apalache.tla.Tool\$.runInScope(Tool.scala:148)
	at at.forsyte.apalache.tla.Tool\$.\$anonfun\$run\$1(Tool.scala:102)
	at scala.runtime.java8.JFunction0\$mcI\$sp.apply(JFunction0\$mcI\$sp.scala:17)
	at at.forsyte.apalache.io.OutputManager\$.\$anonfun\$withState\$1(OutputManager.scala:280)
	at java.base/jdk.internal.vm.ScopedValueContainer.runWithoutScope(ScopedValueContainer.java:112)
	at java.base/jdk.internal.vm.ScopedValueContainer.run(ScopedValueContainer.java:98)
	at java.base/java.lang.ScopedValue\$Carrier.run(ScopedValue.java:510)
	at at.forsyte.apalache.io.OutputManager\$.at\$forsyte\$apalache\$io\$OutputManager\$\$withState(OutputManager.scala:280)
	at at.forsyte.apalache.io.OutputManager\$Scope.run(OutputManager.scala:253)
	at at.forsyte.apalache.io.OutputManager\$.withScope(OutputManager.scala:259)
	at at.forsyte.apalache.tla.Tool\$.run(Tool.scala:102)
	at at.forsyte.apalache.tla.Tool\$.main(Tool.scala:38)
	at at.forsyte.apalache.tla.Tool.main(Tool.scala)
```
</details>

## System information

- Apalache version: `0.63.0 build 67b8ec6`
- OS: `Linux`
- JDK version: `21.0.13.1`

## Triage checklist (for maintainers)

<!-- This section is for maintainers -->

- [ ] Reproduce the bug on the main development branch.
- [ ] Add the issue to the apalache GitHub project.
- [ ] If the bug is high impact, ensure someone available is assigned to fix it.

