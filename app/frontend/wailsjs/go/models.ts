export namespace agents {
	
	export class Settings {
	    chat: string;
	    plan: string;
	    review: string;
	    worker: string;
	    auto_switch: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Settings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.chat = source["chat"];
	        this.plan = source["plan"];
	        this.review = source["review"];
	        this.worker = source["worker"];
	        this.auto_switch = source["auto_switch"];
	    }
	}

}

export namespace claudeinv {
	
	export class MCPServer {
	    name: string;
	    source: string;
	    connector: boolean;
	
	    static createFrom(source: any = {}) {
	        return new MCPServer(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.source = source["source"];
	        this.connector = source["connector"];
	    }
	}
	export class Plugin {
	    id: string;
	    enabled: boolean;
	    skills: string[];
	
	    static createFrom(source: any = {}) {
	        return new Plugin(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.enabled = source["enabled"];
	        this.skills = source["skills"];
	    }
	}
	export class Skill {
	    name: string;
	    description?: string;
	    source: string;
	
	    static createFrom(source: any = {}) {
	        return new Skill(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.description = source["description"];
	        this.source = source["source"];
	    }
	}
	export class Inventory {
	    skills: Skill[];
	    plugins: Plugin[];
	    mcp: MCPServer[];
	
	    static createFrom(source: any = {}) {
	        return new Inventory(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.skills = this.convertValues(source["skills"], Skill);
	        this.plugins = this.convertValues(source["plugins"], Plugin);
	        this.mcp = this.convertValues(source["mcp"], MCPServer);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	

}

export namespace daemon {
	
	export class ChatView {
	    message: string;
	    goal: string;
	    tokens: number;
	
	    static createFrom(source: any = {}) {
	        return new ChatView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.message = source["message"];
	        this.goal = source["goal"];
	        this.tokens = source["tokens"];
	    }
	}
	export class CostView {
	    run: store.Cost;
	    project: store.Cost;
	    limits?: meter.Limits;
	
	    static createFrom(source: any = {}) {
	        return new CostView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.run = this.convertValues(source["run"], store.Cost);
	        this.project = this.convertValues(source["project"], store.Cost);
	        this.limits = this.convertValues(source["limits"], meter.Limits);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class StageView {
	    id: number;
	    goal_id: number;
	    seq: number;
	    title: string;
	    goal: string;
	    done_when: string;
	    depends_on: number[];
	    result: string;
	    done_ms: number;
	    runs: store.StageRun[];
	    ready: boolean;
	
	    static createFrom(source: any = {}) {
	        return new StageView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.goal_id = source["goal_id"];
	        this.seq = source["seq"];
	        this.title = source["title"];
	        this.goal = source["goal"];
	        this.done_when = source["done_when"];
	        this.depends_on = source["depends_on"];
	        this.result = source["result"];
	        this.done_ms = source["done_ms"];
	        this.runs = this.convertValues(source["runs"], store.StageRun);
	        this.ready = source["ready"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class GoalView {
	    id: number;
	    title: string;
	    goal: string;
	    summary: string;
	    state: string;
	    tokens: number;
	    created_ms: number;
	    stages: StageView[];
	    done: number;
	    token_sum: number;
	
	    static createFrom(source: any = {}) {
	        return new GoalView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.title = source["title"];
	        this.goal = source["goal"];
	        this.summary = source["summary"];
	        this.state = source["state"];
	        this.tokens = source["tokens"];
	        this.created_ms = source["created_ms"];
	        this.stages = this.convertValues(source["stages"], StageView);
	        this.done = source["done"];
	        this.token_sum = source["token_sum"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class HCStatus {
	    connected: boolean;
	    version?: string;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new HCStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.connected = source["connected"];
	        this.version = source["version"];
	        this.error = source["error"];
	    }
	}
	export class LandCommit {
	    sha: string;
	    subject: string;
	
	    static createFrom(source: any = {}) {
	        return new LandCommit(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sha = source["sha"];
	        this.subject = source["subject"];
	    }
	}
	export class LandPreview {
	    run: number;
	    target: string;
	    branch: string;
	    commits: LandCommit[];
	    stat: string;
	    files: string[];
	    already: boolean;
	    fast_forward: boolean;
	    conflict_files: string[];
	    dirty: string[];
	    checked_out_at: string;
	    resolving: boolean;
	    worktree: string;
	    blocked: string;
	
	    static createFrom(source: any = {}) {
	        return new LandPreview(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.run = source["run"];
	        this.target = source["target"];
	        this.branch = source["branch"];
	        this.commits = this.convertValues(source["commits"], LandCommit);
	        this.stat = source["stat"];
	        this.files = source["files"];
	        this.already = source["already"];
	        this.fast_forward = source["fast_forward"];
	        this.conflict_files = source["conflict_files"];
	        this.dirty = source["dirty"];
	        this.checked_out_at = source["checked_out_at"];
	        this.resolving = source["resolving"];
	        this.worktree = source["worktree"];
	        this.blocked = source["blocked"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class LandResult {
	    run: number;
	    target: string;
	    commit: string;
	    fast_forward: boolean;
	    already: boolean;
	    cleaned: string[];
	
	    static createFrom(source: any = {}) {
	        return new LandResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.run = source["run"];
	        this.target = source["target"];
	        this.commit = source["commit"];
	        this.fast_forward = source["fast_forward"];
	        this.already = source["already"];
	        this.cleaned = source["cleaned"];
	    }
	}
	export class RunView {
	    auto_merge: boolean;
	    id: number;
	    goal: string;
	    title: string;
	    summary: string;
	    repo: string;
	    base_commit?: string;
	    branch?: string;
	    state: string;
	    created_ms: number;
	    finished_ms?: number;
	    base_branch?: string;
	    landed_into?: string;
	    landed_commit?: string;
	    landed_ms?: number;
	    archived_ms?: number;
	    tasks: store.TaskRow[];
	    target_branch: string;
	    target_checked_out: boolean;
	
	    static createFrom(source: any = {}) {
	        return new RunView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.auto_merge = source["auto_merge"];
	        this.id = source["id"];
	        this.goal = source["goal"];
	        this.title = source["title"];
	        this.summary = source["summary"];
	        this.repo = source["repo"];
	        this.base_commit = source["base_commit"];
	        this.branch = source["branch"];
	        this.state = source["state"];
	        this.created_ms = source["created_ms"];
	        this.finished_ms = source["finished_ms"];
	        this.base_branch = source["base_branch"];
	        this.landed_into = source["landed_into"];
	        this.landed_commit = source["landed_commit"];
	        this.landed_ms = source["landed_ms"];
	        this.archived_ms = source["archived_ms"];
	        this.tasks = this.convertValues(source["tasks"], store.TaskRow);
	        this.target_branch = source["target_branch"];
	        this.target_checked_out = source["target_checked_out"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SendResult {
	    delivered: string;
	    turn: number;
	
	    static createFrom(source: any = {}) {
	        return new SendResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.delivered = source["delivered"];
	        this.turn = source["turn"];
	    }
	}
	export class SessionSpec {
	    project: string;
	    agent: string;
	    model: string;
	    effort: string;
	    permission: string;
	    name: string;
	    prompt: string;
	
	    static createFrom(source: any = {}) {
	        return new SessionSpec(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.project = source["project"];
	        this.agent = source["agent"];
	        this.model = source["model"];
	        this.effort = source["effort"];
	        this.permission = source["permission"];
	        this.name = source["name"];
	        this.prompt = source["prompt"];
	    }
	}
	
	export class Worker {
	    address: string;
	    name?: string;
	    agent?: string;
	    state: string;
	    status?: string;
	    kind?: string;
	    msg?: string;
	    turn: number;
	    cwd?: string;
	    where?: string;
	    labels?: Record<string, string>;
	    task?: string;
	
	    static createFrom(source: any = {}) {
	        return new Worker(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.address = source["address"];
	        this.name = source["name"];
	        this.agent = source["agent"];
	        this.state = source["state"];
	        this.status = source["status"];
	        this.kind = source["kind"];
	        this.msg = source["msg"];
	        this.turn = source["turn"];
	        this.cwd = source["cwd"];
	        this.where = source["where"];
	        this.labels = source["labels"];
	        this.task = source["task"];
	    }
	}
	export class State {
	    project?: string;
	    hc: HCStatus;
	    tasks: store.Task[];
	    workers: Worker[];
	    seq: number;
	
	    static createFrom(source: any = {}) {
	        return new State(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.project = source["project"];
	        this.hc = this.convertValues(source["hc"], HCStatus);
	        this.tasks = this.convertValues(source["tasks"], store.Task);
	        this.workers = this.convertValues(source["workers"], Worker);
	        this.seq = source["seq"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SyncResult {
	    run: number;
	    target: string;
	    branch: string;
	    worktree: string;
	    commit: string;
	    already: boolean;
	    conflicts: string[];
	    resolver?: Worker;
	
	    static createFrom(source: any = {}) {
	        return new SyncResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.run = source["run"];
	        this.target = source["target"];
	        this.branch = source["branch"];
	        this.worktree = source["worktree"];
	        this.commit = source["commit"];
	        this.already = source["already"];
	        this.conflicts = source["conflicts"];
	        this.resolver = this.convertValues(source["resolver"], Worker);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class WorkerView {
	    settings: engine.WorkerSettings;
	    inventory: claudeinv.Inventory;
	    connector_error?: string;
	
	    static createFrom(source: any = {}) {
	        return new WorkerView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.settings = this.convertValues(source["settings"], engine.WorkerSettings);
	        this.inventory = this.convertValues(source["inventory"], claudeinv.Inventory);
	        this.connector_error = source["connector_error"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace engine {
	
	export class BranchChoice {
	    mode: string;
	    name: string;
	    current: string;
	
	    static createFrom(source: any = {}) {
	        return new BranchChoice(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.name = source["name"];
	        this.current = source["current"];
	    }
	}
	export class BranchOption {
	    name: string;
	    checked_out: boolean;
	
	    static createFrom(source: any = {}) {
	        return new BranchOption(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.checked_out = source["checked_out"];
	    }
	}
	export class BranchView {
	    current: string;
	    detached: boolean;
	    commit: string;
	    branches: BranchOption[];
	    suggested: string;
	
	    static createFrom(source: any = {}) {
	        return new BranchView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.current = source["current"];
	        this.detached = source["detached"];
	        this.commit = source["commit"];
	        this.branches = this.convertValues(source["branches"], BranchOption);
	        this.suggested = source["suggested"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class PlanEdit {
	    check?: string;
	    op: string;
	    task: number;
	    other?: number;
	    title?: string;
	    spec?: string;
	    size?: string;
	    agent?: string;
	    depends_on: number[];
	
	    static createFrom(source: any = {}) {
	        return new PlanEdit(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.check = source["check"];
	        this.op = source["op"];
	        this.task = source["task"];
	        this.other = source["other"];
	        this.title = source["title"];
	        this.spec = source["spec"];
	        this.size = source["size"];
	        this.agent = source["agent"];
	        this.depends_on = source["depends_on"];
	    }
	}
	export class SendResult {
	    delivered: string;
	    turn: number;
	
	    static createFrom(source: any = {}) {
	        return new SendResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.delivered = source["delivered"];
	        this.turn = source["turn"];
	    }
	}
	export class TaskDetail {
	    task: store.TaskRow;
	    spec: string;
	    reports: store.Report[];
	    messages: store.Message[];
	    events: store.Event[];
	
	    static createFrom(source: any = {}) {
	        return new TaskDetail(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.task = this.convertValues(source["task"], store.TaskRow);
	        this.spec = source["spec"];
	        this.reports = this.convertValues(source["reports"], store.Report);
	        this.messages = this.convertValues(source["messages"], store.Message);
	        this.events = this.convertValues(source["events"], store.Event);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class TaskDiff {
	    files: string[];
	    stat: string;
	    diff: string;
	    truncated: boolean;
	
	    static createFrom(source: any = {}) {
	        return new TaskDiff(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.files = source["files"];
	        this.stat = source["stat"];
	        this.diff = source["diff"];
	        this.truncated = source["truncated"];
	    }
	}
	export class WorkerSettings {
	    allow?: string[];
	    auto_mode: boolean;
	    skills: string[];
	    plugins: string[];
	    mcp: string[];
	    bundled_skills: boolean;
	    all_tools: boolean;
	    known_connectors?: string[];
	
	    static createFrom(source: any = {}) {
	        return new WorkerSettings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.allow = source["allow"];
	        this.auto_mode = source["auto_mode"];
	        this.skills = source["skills"];
	        this.plugins = source["plugins"];
	        this.mcp = source["mcp"];
	        this.bundled_skills = source["bundled_skills"];
	        this.all_tools = source["all_tools"];
	        this.known_connectors = source["known_connectors"];
	    }
	}

}

export namespace envsetup {
	
	export class Item {
	    id: string;
	    name: string;
	    why: string;
	    required: boolean;
	    state: string;
	    detail?: string;
	    command?: string;
	    terminal: boolean;
	    link: string;
	
	    static createFrom(source: any = {}) {
	        return new Item(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.why = source["why"];
	        this.required = source["required"];
	        this.state = source["state"];
	        this.detail = source["detail"];
	        this.command = source["command"];
	        this.terminal = source["terminal"];
	        this.link = source["link"];
	    }
	}

}

export namespace judge {
	
	export class ChatMessage {
	    role: string;
	    text: string;
	
	    static createFrom(source: any = {}) {
	        return new ChatMessage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.role = source["role"];
	        this.text = source["text"];
	    }
	}

}

export namespace main {
	
	export class ConnInfo {
	    daemon_version: string;
	    projects: string[];
	    project: string;
	
	    static createFrom(source: any = {}) {
	        return new ConnInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.daemon_version = source["daemon_version"];
	        this.projects = source["projects"];
	        this.project = source["project"];
	    }
	}
	export class FolderInfo {
	    path: string;
	    git: boolean;
	    commit: boolean;
	    cera: boolean;
	    claude_trusted: boolean;
	
	    static createFrom(source: any = {}) {
	        return new FolderInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.git = source["git"];
	        this.commit = source["commit"];
	        this.cera = source["cera"];
	        this.claude_trusted = source["claude_trusted"];
	    }
	}

}

export namespace meter {
	
	export class Limits {
	    primary_percent: number;
	    primary_window_min: number;
	    primary_resets_at: number;
	    weekly_percent: number;
	    weekly_resets_at: number;
	    seen_ms: number;
	
	    static createFrom(source: any = {}) {
	        return new Limits(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.primary_percent = source["primary_percent"];
	        this.primary_window_min = source["primary_window_min"];
	        this.primary_resets_at = source["primary_resets_at"];
	        this.weekly_percent = source["weekly_percent"];
	        this.weekly_resets_at = source["weekly_resets_at"];
	        this.seen_ms = source["seen_ms"];
	    }
	}

}

export namespace quota {
	
	export class Bucket {
	    id: string;
	    name: string;
	    window_min?: number;
	    used_percent?: number;
	    resets_ms?: number;
	
	    static createFrom(source: any = {}) {
	        return new Bucket(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.window_min = source["window_min"];
	        this.used_percent = source["used_percent"];
	        this.resets_ms = source["resets_ms"];
	    }
	}
	export class Agent {
	    agent: string;
	    state: string;
	    source: string;
	    observed_ms: number;
	    allowed?: boolean;
	    error: string;
	    buckets: Bucket[];
	
	    static createFrom(source: any = {}) {
	        return new Agent(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.agent = source["agent"];
	        this.state = source["state"];
	        this.source = source["source"];
	        this.observed_ms = source["observed_ms"];
	        this.allowed = source["allowed"];
	        this.error = source["error"];
	        this.buckets = this.convertValues(source["buckets"], Bucket);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace skillshare {
	
	export class Change {
	    target: string;
	    name: string;
	    action: string;
	
	    static createFrom(source: any = {}) {
	        return new Change(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.target = source["target"];
	        this.name = source["name"];
	        this.action = source["action"];
	    }
	}
	export class Skill {
	    name: string;
	    in: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new Skill(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.in = source["in"];
	    }
	}
	export class View {
	    installed: boolean;
	    configured: boolean;
	    version?: string;
	    source?: string;
	    skills: Skill[];
	    changes: Change[];
	    key: string;
	    error?: string;
	    warnings: string[];
	
	    static createFrom(source: any = {}) {
	        return new View(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.installed = source["installed"];
	        this.configured = source["configured"];
	        this.version = source["version"];
	        this.source = source["source"];
	        this.skills = this.convertValues(source["skills"], Skill);
	        this.changes = this.convertValues(source["changes"], Change);
	        this.key = source["key"];
	        this.error = source["error"];
	        this.warnings = source["warnings"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace store {
	
	export class Tokens {
	    input: number;
	    cache_write: number;
	    cache_read: number;
	    output: number;
	    total: number;
	    calls: number;
	
	    static createFrom(source: any = {}) {
	        return new Tokens(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.input = source["input"];
	        this.cache_write = source["cache_write"];
	        this.cache_read = source["cache_read"];
	        this.output = source["output"];
	        this.total = source["total"];
	        this.calls = source["calls"];
	    }
	}
	export class Cost {
	    run_id?: number;
	    wax: Tokens;
	    honey: Tokens;
	    by_task: Record<number, Tokens>;
	    by_role: Record<string, Tokens>;
	
	    static createFrom(source: any = {}) {
	        return new Cost(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.run_id = source["run_id"];
	        this.wax = this.convertValues(source["wax"], Tokens);
	        this.honey = this.convertValues(source["honey"], Tokens);
	        this.by_task = this.convertValues(source["by_task"], Tokens, true);
	        this.by_role = this.convertValues(source["by_role"], Tokens, true);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Event {
	    seq: number;
	    ms: number;
	    run_id?: number;
	    task_id?: number;
	    source: string;
	    type: string;
	    key?: string;
	    data: number[];
	
	    static createFrom(source: any = {}) {
	        return new Event(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.seq = source["seq"];
	        this.ms = source["ms"];
	        this.run_id = source["run_id"];
	        this.task_id = source["task_id"];
	        this.source = source["source"];
	        this.type = source["type"];
	        this.key = source["key"];
	        this.data = source["data"];
	    }
	}
	export class Message {
	    id: string;
	    task_id: number;
	    ms: number;
	    sender: string;
	    text: string;
	    delivered: string;
	    turn: number;
	
	    static createFrom(source: any = {}) {
	        return new Message(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.task_id = source["task_id"];
	        this.ms = source["ms"];
	        this.sender = source["sender"];
	        this.text = source["text"];
	        this.delivered = source["delivered"];
	        this.turn = source["turn"];
	    }
	}
	export class Report {
	    id: number;
	    task_id: number;
	    attempt: number;
	    ms: number;
	    status: string;
	    summary: string;
	    file?: string;
	    commit?: string;
	
	    static createFrom(source: any = {}) {
	        return new Report(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.task_id = source["task_id"];
	        this.attempt = source["attempt"];
	        this.ms = source["ms"];
	        this.status = source["status"];
	        this.summary = source["summary"];
	        this.file = source["file"];
	        this.commit = source["commit"];
	    }
	}
	export class StageInput {
	    id: number;
	    title: string;
	    goal: string;
	    done_when: string;
	    depends_on: number[];
	
	    static createFrom(source: any = {}) {
	        return new StageInput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.title = source["title"];
	        this.goal = source["goal"];
	        this.done_when = source["done_when"];
	        this.depends_on = source["depends_on"];
	    }
	}
	export class StageRun {
	    id: number;
	    stage_id: number;
	    state: string;
	    tasks: number;
	    merged: number;
	    waiting: number;
	    landed: boolean;
	    summary: string;
	    tokens: number;
	
	    static createFrom(source: any = {}) {
	        return new StageRun(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.stage_id = source["stage_id"];
	        this.state = source["state"];
	        this.tasks = source["tasks"];
	        this.merged = source["merged"];
	        this.waiting = source["waiting"];
	        this.landed = source["landed"];
	        this.summary = source["summary"];
	        this.tokens = source["tokens"];
	    }
	}
	export class Task {
	    id: number;
	    run_id: number;
	    title: string;
	    agent: string;
	    state: string;
	    attempt: number;
	    terminal?: string;
	    branch?: string;
	    updated_ms: number;
	
	    static createFrom(source: any = {}) {
	        return new Task(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.run_id = source["run_id"];
	        this.title = source["title"];
	        this.agent = source["agent"];
	        this.state = source["state"];
	        this.attempt = source["attempt"];
	        this.terminal = source["terminal"];
	        this.branch = source["branch"];
	        this.updated_ms = source["updated_ms"];
	    }
	}
	export class TaskRow {
	    id: number;
	    run_id: number;
	    seq: number;
	    title: string;
	    spec?: string;
	    spec_path: string;
	    scope: string[];
	    depends_on: number[];
	    agent: string;
	    check?: string;
	    size: string;
	    model?: string;
	    state: string;
	    attempt: number;
	    resumes?: number;
	    worktree?: string;
	    branch?: string;
	    terminal?: string;
	    session_id?: string;
	    start_turn: number;
	    note?: string;
	    updated_ms: number;
	    reported_block?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new TaskRow(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.run_id = source["run_id"];
	        this.seq = source["seq"];
	        this.title = source["title"];
	        this.spec = source["spec"];
	        this.spec_path = source["spec_path"];
	        this.scope = source["scope"];
	        this.depends_on = source["depends_on"];
	        this.agent = source["agent"];
	        this.check = source["check"];
	        this.size = source["size"];
	        this.model = source["model"];
	        this.state = source["state"];
	        this.attempt = source["attempt"];
	        this.resumes = source["resumes"];
	        this.worktree = source["worktree"];
	        this.branch = source["branch"];
	        this.terminal = source["terminal"];
	        this.session_id = source["session_id"];
	        this.start_turn = source["start_turn"];
	        this.note = source["note"];
	        this.updated_ms = source["updated_ms"];
	        this.reported_block = source["reported_block"];
	    }
	}

}

export namespace update {
	
	export class Release {
	    version: string;
	    notes: string;
	    size: number;
	    page_url: string;
	    installable: boolean;
	    reason?: string;
	
	    static createFrom(source: any = {}) {
	        return new Release(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.notes = source["notes"];
	        this.size = source["size"];
	        this.page_url = source["page_url"];
	        this.installable = source["installable"];
	        this.reason = source["reason"];
	    }
	}
	export class Result {
	    from: string;
	    version: string;
	    ok: boolean;
	    error?: string;
	    at_ms: number;
	
	    static createFrom(source: any = {}) {
	        return new Result(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.from = source["from"];
	        this.version = source["version"];
	        this.ok = source["ok"];
	        this.error = source["error"];
	        this.at_ms = source["at_ms"];
	    }
	}
	export class Status {
	    current: string;
	    dev: boolean;
	    auto_check: boolean;
	    checking: boolean;
	    checked_ms: number;
	    check_error?: string;
	    release?: Release;
	    phase: string;
	    received: number;
	    error?: string;
	    last?: Result;
	
	    static createFrom(source: any = {}) {
	        return new Status(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.current = source["current"];
	        this.dev = source["dev"];
	        this.auto_check = source["auto_check"];
	        this.checking = source["checking"];
	        this.checked_ms = source["checked_ms"];
	        this.check_error = source["check_error"];
	        this.release = this.convertValues(source["release"], Release);
	        this.phase = source["phase"];
	        this.received = source["received"];
	        this.error = source["error"];
	        this.last = this.convertValues(source["last"], Result);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

