import Testing

@testable import LumberjackMenuBar

struct SetupWarningTests {
    private func warning(
        _ state: Lumberjack_V1_SetupState, error: String = "", pullRequest: Lumberjack_V1_PullRequestState? = nil
    ) -> SetupWarning? {
        MenuBarPresentation.setupWarning(
            stubWorktree(branch: "a", path: "/a", setupState: state, setupError: error, pullRequest: pullRequest))
    }

    @Test(arguments: [nil, Lumberjack_V1_PullRequestState()])
    func flagsSetupThatHasNotSucceeded(pullRequest: Lumberjack_V1_PullRequestState?) {
        #expect(warning(.pending, pullRequest: pullRequest)?.label == "Setup not run")
        #expect(warning(.untrusted, pullRequest: pullRequest)?.label == "Setup untrusted")
        #expect(warning(.failed, error: "exit status 1", pullRequest: pullRequest)?.label == "Setup failed")
    }

    @Test
    func reasonsNameTheCauseAndTheFix() {
        #expect(warning(.pending)?.reason.contains("lumberjack setup-steps run") == true)
        #expect(warning(.pending, error: "git timed out")?.reason.contains("git timed out") == true)
        #expect(warning(.untrusted)?.reason.contains("lumberjack sync") == true)
        #expect(warning(.failed, error: "exit status 1")?.reason.contains("exit status 1") == true)
    }

    @Test(arguments: [Lumberjack_V1_SetupState.succeeded, .unspecified, .UNRECOGNIZED(99)])
    func staysQuietOtherwise(state: Lumberjack_V1_SetupState) {
        #expect(warning(state) == nil)
    }
}
