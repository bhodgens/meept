// Shared offline base for every test double that stands in for
// [SdkApiClient].
//
// WHY THIS EXISTS (drift class, 2026-12-29)
// -----------------------------------------
// A test fake written as `class _Fake extends HermeticSdkClient` inherits the REAL
// dio-backed implementation for every method it does not override. That is a
// silent time bomb: when the SDK grows a method (e.g. `listCollections`, added
// with the collections lane) and a provider starts calling it from a path the
// test exercises (`loadSessions` -> `listCollections`), the fake quietly issues
// a real HTTP request to localhost. Under a widget test's fake clock the dio
// connect/receive timers and the retry interceptor's backoff never fire, so the
// request never settles and the whole suite HANGS for minutes instead of
// failing. That is exactly how the shell-sessions QA file hung.
//
// CONTRACT
// --------
// This class overrides EVERY public method of [SdkApiClient] with a hermetic
// empty/default answer: empty collections and maps, '' for config blobs, null
// for optional payloads, an unaccepted [ChatSubmitAck] for submits, and
// immediate no-op completions for writes. Nothing here performs I/O - the dio
// instance is created but never asked to send.
//
// A fake that extends this class can therefore only ever answer locally. Any
// SDK surface it does not implement itself reads as "empty backend", never as
// "go ask the daemon". Adding a public method to [SdkApiClient] WITHOUT adding
// the matching override here turns `test/services/sdk_fake_surface_test.dart`
// red (surface-coverage contract) and would make every derived fake fall back
// to the network again.
//
// DELIBERATELY INHERITED (not overridden)
// ---------------------------------------
//   * `dio`             - the transport accessor; tests install counting or
//                         scripted adapters through it.
//   * `baseUrl`, `buildBaseUrl`, `reconnectState`, `retryInterceptor`
//                         - plain fields/getters set by the super constructor.
//   * `dispose()`       - closes the (never used) dio; no network.
//
// Keep overrides alphabetical; `dart format` owns layout.

import 'dart:typed_data';

import 'package:dio/dio.dart' show CancelToken;
import 'package:meept_client/meept_client.dart' as sdk;

import 'package:meept_ui/models/api_models.dart'
    show
        ReviewBreakdownRow,
        SearchResults,
        SearchScope,
        SemanticSearchResults,
        Session;
import 'package:meept_ui/models/collection.dart'
    show Collection, CollectionMember;
import 'package:meept_ui/services/sdk_client.dart';

/// Offline base for test doubles of [SdkApiClient].
///
/// See the file header for the drift class this closes and the coverage
/// contract every subclass inherits.
class HermeticSdkClient extends SdkApiClient {
  // `host` stays a forwarded parameter instead of `super.host` so it can keep
  // a local default: fakes that declare no constructor of their own (and
  // therefore inherit this one) stay constructible without naming a host.
  // ignore: use_super_parameters
  HermeticSdkClient({
    String host = 'localhost',
    super.port,
    super.apiKey,
    super.scheme = 'https',
    super.reconnectState,
    super.retrySleep,
  }) : super(host: host);

  /// In-memory MCP server entries for tests (daemon ServerStatusEntry shape:
  /// `{'config': {...}, 'stats': {...}}`).
  final List<Map<String, dynamic>> mcpServers = <Map<String, dynamic>>[];

  /// In-memory structured models config for tests
  /// (`{slots: {...}, aliases: {...}, providers: [...]}`).
  Map<String, dynamic> modelsStructured = <String, dynamic>{
    'slots': <String, dynamic>{},
    'aliases': <String, dynamic>{},
    'providers': <dynamic>[],
  };

  Map<String, dynamic> _mcpEntry(String name) {
    for (final entry in mcpServers) {
      final cfg = entry['config'];
      if (cfg is Map && cfg['name'] == name) return entry;
    }
    return const <String, dynamic>{};
  }

  @override
  Future<Map<String, dynamic>> setupStatus() async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> setupCatalog() async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> setupPlan(Map<String, dynamic> options) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> setupApply(String planId) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> setupRun(String runId) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> setupVerify() async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> setupCredentialGet(String provider) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> setupCredentialPut(
    String provider,
    String apiKey,
  ) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> setupCredentialDelete(String provider) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> setupPairCode() async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> setupDevices() async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> setupRevokeDevice(String id) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> acceptPendingChange(String id) async =>
      const <String, dynamic>{};

  @override
  Future<Collection> addCollectionMember(
    String collectionId,
    String sessionId, {
    String? note,
  }) async => const Collection(id: '', name: '');

  @override
  Future<Collection> addCollectionAutomation(
    String collectionId,
    String automationId,
  ) async => const Collection(id: '', name: '');

  @override
  Future<Map<String, dynamic>> applyReflectionProposal(String id) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> approvePlan(
    String id, {
    String? sessionID,
    String? by,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> approveTask(String id) async =>
      const <String, dynamic>{};

  @override
  Future<void> archiveSession(
    String sessionId, {
    required bool archived,
  }) async {}

  @override
  Future<Map<String, dynamic>> browseDirectories({String? path}) async =>
      const <String, dynamic>{};

  @override
  Future<void> cancelTask(String id) async {}

  @override
  Future<void> checkoutBranch(String projectId, String branch) async {}

  @override
  Future<void> clearTerminalHistory() async {}

  @override
  Future<Map<String, dynamic>> confirmPlan(
    String id, {
    String? sessionID,
    String? by,
  }) async => const <String, dynamic>{};

  @override
  Future<void> createCalendarEvent({
    required String summary,
    required DateTime start,
    required DateTime end,
    String? description,
  }) async {}

  @override
  Future<Collection> createCollection({
    required String name,
    String description = '',
    List<String> sessionIds = const <String>[],
    List<String> automationIds = const <String>[],
  }) async => const Collection(id: '', name: '');

  @override
  Future<Map<String, dynamic>> createDirectoryUnderProjects({
    required String path,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> createEmployee(
    Map<String, dynamic> body,
  ) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> createMcpServer(
    Map<String, dynamic> config,
  ) async {
    final entry = <String, dynamic>{
      'config': Map<String, dynamic>.from(config),
      'stats': <String, dynamic>{
        'state': (config['enabled'] == false) ? 'disabled' : 'active',
        'requests': 0,
        'errors': 0,
      },
    };
    mcpServers.add(entry);
    return entry;
  }

  @override
  Future<Map<String, dynamic>> createSession({
    required String title,
    String? agentId,
    String? cwd,
    String? projectId,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> createTask({
    required String title,
    String? sessionId,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> createWorktree({
    required String sessionId,
    String? projectId,
  }) async => const <String, dynamic>{};

  @override
  Future<void> deleteCollection(String collectionId) async {}

  @override
  Future<void> deleteMcpServer(String name) async {
    mcpServers.removeWhere(
      (e) => e['config'] is Map && (e['config'] as Map)['name'] == name,
    );
  }

  @override
  Future<void> deletePromptRaw(String path) async {}

  @override
  Future<void> deleteSchedulerJob(String id) async {}

  @override
  Future<void> deleteSession(String id) async {}

  @override
  Future<void> deleteTask(String id) async {}

  @override
  Future<Map<String, dynamic>> enqueueQueueJob({
    required String type,
    required String prompt,
    String? taskId,
    String? sessionId,
    int? priority,
  }) async => const <String, dynamic>{};

  @override
  Future<sdk.ExecuteResult?> executeCommand(String command) async => null;

  @override
  Future<Map<String, dynamic>> executeCommandRaw(String command) async =>
      const <String, dynamic>{};

  @override
  Future<sdk.ExecuteResult?> executeSkill({
    required String slug,
    required String prompt,
  }) async => null;

  @override
  Future<sdk.ExecuteResult?> executeSkillWithParams({
    required String slug,
    required Map<String, dynamic> params,
  }) async => null;

  @override
  Future<Map<String, dynamic>> executeSkillWithParamsRaw({
    required String slug,
    required Map<String, dynamic> params,
  }) async => const <String, dynamic>{};

  @override
  Future<void> failQueueJob(String jobId, {required String error}) async {}

  @override
  Future<Map<String, dynamic>> generateSessionDescription({
    required String sessionId,
    required String firstMessage,
    String projectName = '',
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getAcpAgents() async =>
      const <String, dynamic>{};

  @override
  Future<Session> forkSession(
    String sessionId,
    int fromMessageId, {
    String? name,
  }) async => Session(
    id: '',
    title: '',
    createdAt: DateTime.fromMillisecondsSinceEpoch(0, isUtc: true),
  );

  @override
  Future<Map<String, dynamic>> getAcpPermissions() async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getActivity({
    String? since,
    String? until,
    String? sort,
    String? taskId,
    String? planId,
    String? agentId,
    List<String>? kinds,
    int? limit,
    int? offset,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getActivityFindings({
    String? employeeId,
    String? since,
    String? severity,
    bool? resolved,
    int? limit,
    int? offset,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getActivityOverview() async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getActivityRecent({int? limit}) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getAgent(String id) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getAgentReview(String employeeId) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getAgentsRoster() async =>
      const <String, dynamic>{};

  @override
  Future<sdk.CalendarEvent?> getCalendarToday() async => null;

  @override
  Future<Map<String, dynamic>> getCalendarTodayRaw() async =>
      const <String, dynamic>{};

  // No capability rows: the tools directory keeps its ready-by-default shape
  // in hermetic widget tests (an empty answer is "the daemon said nothing").
  @override
  Future<List<ToolCapability>> getCapabilities() async =>
      const <ToolCapability>[];

  @override
  Future<List<String>> getChildTasks({required String sessionId}) async =>
      const <String>[];

  @override
  Future<String> getClientConfig() async => '';

  @override
  Future<({Collection collection, List<CollectionMember> members})>
  getCollection(String collectionId) async => (
    collection: const Collection(id: '', name: ''),
    members: const <CollectionMember>[],
  );

  @override
  Future<Map<String, dynamic>> getDaemonStatus() async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getDaemonStatusRaw() async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getDefaultModel() async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getDispatchTrace(String sessionId) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getDndState() async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getDraft(String id) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getEvalRun(String runId) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getExecutionHistogram(String agentId) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getExecutionRuns({
    String? agentId,
    int? limit,
    String? since,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getIntakeStatus() async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getLiveMetrics() async =>
      const <String, dynamic>{};

  @override
  Future<MainConfigFile> getMainConfig() async =>
      const MainConfigFile(path: '', content: '', writable: false);

  @override
  Future<String> getMenubarConfig() async => '';

  @override
  Future<List<Map<String, dynamic>>> getMessages(
    String id, {
    int offset = 0,
    int limit = 1000,
  }) async => const <Map<String, dynamic>>[];

  @override
  Future<({List<Map<String, dynamic>> messages, int total})> getMessagesPage(
    String id, {
    int offset = 0,
    int limit = 200,
    bool includeToolCalls = false,
  }) async => (messages: const <Map<String, dynamic>>[], total: 0);

  @override
  Future<String> getModelsConfig() async => '';

  @override
  Future<Map<String, dynamic>> getModelsStructured() async =>
      Map<String, dynamic>.from(modelsStructured);

  @override
  Future<Map<String, dynamic>> getOrchestratorConfig() async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getPlan(String id) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getProjectStatus(String projectId) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getPromptRaw(String path) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getQueueStats() async =>
      const <String, dynamic>{};

  @override
  Future<List<sdk.MemoryResult>> getRecentMemories({int limit = 10}) async =>
      const <sdk.MemoryResult>[];

  @override
  Future<List<Map<String, dynamic>>> getRecentMemoriesRaw({
    int limit = 10,
  }) async => const <Map<String, dynamic>>[];

  @override
  Future<List<Map<String, dynamic>>> getReflectionProposalsRaw() async =>
      const <Map<String, dynamic>>[];

  @override
  Future<List<ReviewBreakdownRow>> getReviewBreakdown({
    String window = '24h',
  }) async => const <ReviewBreakdownRow>[];

  @override
  Future<Map<String, dynamic>> getReviewMetrics({
    String window = '30d',
    String groupBy = 'model',
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getSchedulerJob(String id) async =>
      const <String, dynamic>{};

  @override
  Future<List<Map<String, dynamic>>> getSchedulerJobHistory(
    String id, {
    int limit = 50,
    String? before,
  }) async => const <Map<String, dynamic>>[];

  @override
  Future<Map<String, dynamic>> addSchedulerJob({
    required String name,
    required String schedule,
    required String prompt,
    String type = 'agent',
    bool enabled = true,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getSession(String id) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getSessionLineage(String id) async =>
      const <String, dynamic>{};

  @override
  Future<sdk.SkillUIDescriptor?> getSkillUi(String slug) async => null;

  @override
  Future<Map<String, dynamic>> getSkillUiRaw(String slug) async =>
      const <String, dynamic>{};

  @override
  Future<List<sdk.SkillInfo>> getSkills({String? category}) async =>
      const <sdk.SkillInfo>[];

  @override
  Future<List<Map<String, dynamic>>> getSkillsRaw({String? category}) async =>
      const <Map<String, dynamic>>[];

  @override
  Future<Map<String, dynamic>> getStepToolCalls(String stepId) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> getTask(String id) async =>
      const <String, dynamic>{};

  @override
  Future<List<Map<String, dynamic>>> getTaskSteps(String id) async =>
      const <Map<String, dynamic>>[];

  @override
  Future<sdk.CommandHistory?> getTerminalHistory() async => null;

  @override
  Future<Map<String, dynamic>> getTerminalHistoryRaw() async =>
      const <String, dynamic>{};

  @override
  Future<String> getUIState() async => '';

  @override
  Future<Map<String, dynamic>?> getUsageRollup({
    required String projectId,
    int days = 30,
  }) async => null;

  @override
  Future<Map<String, dynamic>> getUsageSession(String sessionId) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> healthCheck() async => const <String, dynamic>{};

  @override
  Future<List<Map<String, dynamic>>> listAgents() async =>
      const <Map<String, dynamic>>[];

  @override
  Future<List<Map<String, dynamic>>> listBranches(String projectId) async =>
      const <Map<String, dynamic>>[];

  @override
  Future<List<Map<String, dynamic>>> listChangesJournal({
    String? sessionId,
    int? limit,
  }) async => const <Map<String, dynamic>>[];

  @override
  Future<List<Collection>> listCollections() async => const <Collection>[];

  @override
  Future<List<Map<String, dynamic>>> listCustomCommands() async =>
      const <Map<String, dynamic>>[];

  @override
  Future<List<Map<String, dynamic>>> listEmployeeGoals(
    String employeeId,
  ) async => const <Map<String, dynamic>>[];

  @override
  Future<List<Map<String, dynamic>>> listEmployees() async =>
      const <Map<String, dynamic>>[];

  @override
  Future<List<Map<String, dynamic>>> listEvalRuns() async =>
      const <Map<String, dynamic>>[];

  @override
  Future<List<Map<String, dynamic>>> listJobs({String? agentId}) async =>
      const <Map<String, dynamic>>[];

  @override
  Future<List<Map<String, dynamic>>> listMcpServers() async =>
      mcpServers.map((e) => Map<String, dynamic>.of(e)).toList();

  @override
  Future<List<Map<String, dynamic>>> listMemoryFacts({
    String? kind,
    String? query,
  }) async => const <Map<String, dynamic>>[];

  @override
  Future<Map<String, dynamic>> listMemoryReviewQueue({
    int limit = 50,
    int offset = 0,
  }) async => const <String, dynamic>{};

  @override
  Future<List<Map<String, dynamic>>> listPendingChanges(
    String sessionId, {
    CancelToken? cancelToken,
  }) async => const <Map<String, dynamic>>[];

  @override
  Future<List<Map<String, dynamic>>> listPlans({
    String? projectId,
    int limit = 50,
  }) async => const <Map<String, dynamic>>[];

  @override
  Future<List<Map<String, dynamic>>> listPlansBySession(
    String sessionId,
  ) async => const <Map<String, dynamic>>[];

  @override
  Future<List<Map<String, dynamic>>> listProjects() async =>
      const <Map<String, dynamic>>[];

  @override
  Future<List<Map<String, dynamic>>> listPromptsRaw() async =>
      const <Map<String, dynamic>>[];

  @override
  Future<List<Map<String, dynamic>>> listSchedulerJobs() async =>
      const <Map<String, dynamic>>[];

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async => const <Map<String, dynamic>>[];

  @override
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async => const <Map<String, dynamic>>[];

  /// In-memory store of user palette variants saved through
  /// [saveUserTheme]; subclasses can pre-seed it to test the web palette
  /// sync and read it after a save to assert what landed.
  final Map<String, Map<String, String>> userThemes = {};

  @override
  Future<Map<String, Map<String, String>>> listUserThemes() async => {
    for (final entry in userThemes.entries)
      entry.key: Map<String, String>.of(entry.value),
  };

  @override
  Future<Map<String, dynamic>> markResolved({
    required String predictionId,
    required String outcome,
    bool confirmed = false,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> markSuperseded({
    required String oldId,
    required String newId,
    bool confirmed = false,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> pauseAgent(String agentId) async =>
      const <String, dynamic>{};

  @override
  Future<void> pauseSchedulerJob(String id) async {}

  @override
  Future<Map<String, dynamic>> promoteClaim({
    required String id,
    bool confirmed = false,
    String reason = '',
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> purgeAutoClaims({
    required Map<String, dynamic> body,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> putPromptRaw(
    String path,
    String content,
  ) async => const <String, dynamic>{};

  @override
  Future<List<sdk.MemoryResult>> queryMemory({
    required String query,
    int limit = 10,
    String? category,
  }) async => const <sdk.MemoryResult>[];

  @override
  Future<List<Map<String, dynamic>>> queryMemoryRaw({
    required String query,
    int limit = 10,
    String? category,
  }) async => const <Map<String, dynamic>>[];

  @override
  Future<Map<String, dynamic>> readdirProject({String? prefix}) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> rebindProject({
    required String projectId,
    required String path,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> recordDecisionReview({
    required String decisionId,
    required String actualOutcome,
    bool confirmed = false,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> rejectClaim({
    required String id,
    bool confirmed = false,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> rejectPendingChange(String id) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> rejectPlan(
    String id, {
    String? sessionID,
    String? by,
    String? reason,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> rejectTask(String id, {String? reason}) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> rememberReflection({
    required String target,
    required String change,
    required String justification,
  }) async => const <String, dynamic>{};

  @override
  Future<Collection> removeCollectionMember(
    String collectionId,
    String sessionId,
  ) async => const Collection(id: '', name: '');

  @override
  Future<Collection> removeCollectionAutomation(
    String collectionId,
    String automationId,
  ) async => const Collection(id: '', name: '');

  @override
  Future<void> removeWorktree({required String sessionId}) async {}

  @override
  Future<Map<String, dynamic>> renameProject({
    required String projectId,
    required String newName,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> resolveAcpPermission({
    required String id,
    required String decision,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> resumeAgent(String agentId) async =>
      const <String, dynamic>{};

  @override
  Future<void> resumeSchedulerJob(String id) async {}

  @override
  Future<void> retryQueueJob(String jobId) async {}

  @override
  Future<Map<String, dynamic>> revertJournalEntry(String id) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> revisePlan(
    String id, {
    String? sessionID,
    String? feedback,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> runSchedulerJob(String id) async =>
      const <String, dynamic>{};

  @override
  Future<void> saveClientConfig(String content) async {}

  @override
  Future<void> saveMainConfig(String content) async {}

  @override
  Future<void> saveMenubarConfig(String content) async {}

  @override
  Future<void> saveModelsConfig(String content) async {}

  @override
  Future<Map<String, dynamic>> saveModelsStructured({
    Map<String, dynamic>? slots,
    Map<String, dynamic>? aliases,
  }) async {
    final next = <String, dynamic>{
      'slots': Map<String, dynamic>.from(
        (modelsStructured['slots'] as Map?) ?? <String, dynamic>{},
      ),
      'aliases': Map<String, dynamic>.from(
        (modelsStructured['aliases'] as Map?) ?? <String, dynamic>{},
      ),
      'providers': modelsStructured['providers'] ?? <dynamic>[],
    };
    if (slots != null) {
      (next['slots'] as Map<String, dynamic>).addAll(slots);
    }
    if (aliases != null) {
      final target = next['aliases'] as Map<String, dynamic>;
      aliases.forEach((name, value) {
        if (value == null) {
          target.remove(name);
        } else {
          target[name] = value;
        }
      });
    }
    modelsStructured = next;
    return Map<String, dynamic>.from(modelsStructured);
  }

  @override
  Future<Map<String, dynamic>> saveOrchestratorConfig(
    Map<String, dynamic> oc,
  ) async => const <String, dynamic>{};

  @override
  Future<void> saveUserTheme({
    required String name,
    required Map<String, String> roles,
  }) async {
    userThemes[name] = Map<String, String>.of(roles);
  }

  @override
  Future<Map<String, dynamic>> sealTask(String id) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> search({
    required String query,
    String? scope,
    String? mode,
  }) async => const <String, dynamic>{};

  @override
  Future<SemanticSearchResults> searchSemantic({
    required String query,
    SearchScope scope = SearchScope.all,
    int limit = 20,
    String? mode,
  }) async => const SemanticSearchResults();

  @override
  Future<SearchResults> searchWithScope({
    required String query,
    SearchScope scope = SearchScope.all,
    String? mode,
  }) async => const SearchResults();

  @override
  Future<Map<String, dynamic>> sendChatMessage({
    required String message,
    String? conversationId,
    String? agentId,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> sendChatMessageWithParts({
    required String message,
    String? conversationId,
    String? agentId,
    List<Map<String, dynamic>>? parts,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> sendFollowUpMessage({
    required String message,
    required String conversationId,
    String? source,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> sendSteerMessage({
    required String message,
    required String conversationId,
    String? source,
  }) async => const <String, dynamic>{};

  @override
  Future<void> setClientConfig(Map<String, dynamic> patch) async {}

  @override
  Future<Map<String, dynamic>> setDnd({required bool enabled}) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> setEmployeeGoalGate({
    required String employeeId,
    required String goalId,
    String? command,
    int timeoutSeconds = 300,
    bool skipWhenUnchanged = true,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> setMcpServerEnabled(
    String name,
    bool enabled,
  ) async {
    final entry = _mcpEntry(name);
    if (entry.isEmpty) return const <String, dynamic>{};
    final cfg = Map<String, dynamic>.from(entry['config'] as Map);
    cfg['enabled'] = enabled;
    final stats = Map<String, dynamic>.from(entry['stats'] as Map);
    stats['state'] = enabled ? 'active' : 'disabled';
    entry['config'] = cfg;
    entry['stats'] = stats;
    return entry;
  }

  @override
  Future<Map<String, dynamic>> setProject({
    required String sessionId,
    String? projectId,
    String? path,
  }) async => const <String, dynamic>{};

  @override
  Future<void> setUIState(String content) async {}

  @override
  Future<Map<String, dynamic>> skipReflectionProposal(String id) async =>
      const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> stopSession({required String sessionId}) async =>
      const <String, dynamic>{};

  @override
  Future<ChatSubmitAck> submitChat(sdk.ChatRequest req) async =>
      const ChatSubmitAck(
        turnId: '',
        conversationId: '',
        sessionId: '',
        accepted: false,
      );

  @override
  Future<ChatSubmitAck> submitChatRaw(Map<String, dynamic> body) async =>
      const ChatSubmitAck(
        turnId: '',
        conversationId: '',
        sessionId: '',
        accepted: false,
      );

  @override
  Future<ChatSubmitAck> submitTurn({
    required String message,
    String? conversationId,
    String? agentId,
    List<Map<String, dynamic>>? parts,
  }) async => const ChatSubmitAck(
    turnId: '',
    conversationId: '',
    sessionId: '',
    accepted: false,
  );

  @override
  Future<Map<String, dynamic>> updateAgent(
    String id,
    Map<String, dynamic> config,
  ) async => const <String, dynamic>{};

  @override
  Future<Collection> updateCollection(
    String collectionId, {
    String? name,
    String? description,
  }) async => const Collection(id: '', name: '');

  @override
  Future<Map<String, dynamic>> updateMcpServer(
    String name,
    Map<String, dynamic> config,
  ) async {
    final entry = _mcpEntry(name);
    final cfg = Map<String, dynamic>.from(config);
    cfg['name'] = name;
    final stats = entry.isEmpty
        ? <String, dynamic>{'state': 'active', 'requests': 0, 'errors': 0}
        : Map<String, dynamic>.from(entry['stats'] as Map);
    if (entry.isEmpty) {
      mcpServers.add(<String, dynamic>{'config': cfg, 'stats': stats});
    } else {
      entry['config'] = cfg;
      entry['stats'] = stats;
    }
    return <String, dynamic>{'config': cfg, 'stats': stats};
  }

  @override
  Future<Map<String, dynamic>> updateSessionDescription(
    String sessionId,
    String description,
  ) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> updateTask(
    String id, {
    String? name,
    String? state,
  }) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> uploadFile(
    Uint8List bytes,
    String filename,
    String mimeType,
  ) async => const <String, dynamic>{};

  @override
  Future<Map<String, dynamic>> validatePromptRaw(String? name) async =>
      const <String, dynamic>{};
}
