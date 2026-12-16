export namespace main {
	
	export class Config {
	    mode: string;
	    wg_key: string;
	    wg_pub: string;
	    wg_server_pub: string;
	    wg_addr: string;
	    mtu: number;
	    endpoint: string;
	    peer: string;
	    secret: string;
	    identity: string;
	    vk_link: string;
	    token: string;
	    app_key: string;
	    split_ru: boolean;
	    bypass_cidrs: string[];
	
	    static createFrom(source: any = {}) {
	        return new Config(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.wg_key = source["wg_key"];
	        this.wg_pub = source["wg_pub"];
	        this.wg_server_pub = source["wg_server_pub"];
	        this.wg_addr = source["wg_addr"];
	        this.mtu = source["mtu"];
	        this.endpoint = source["endpoint"];
	        this.peer = source["peer"];
	        this.secret = source["secret"];
	        this.identity = source["identity"];
	        this.vk_link = source["vk_link"];
	        this.token = source["token"];
	        this.app_key = source["app_key"];
	        this.split_ru = source["split_ru"];
	        this.bypass_cidrs = source["bypass_cidrs"];
	    }
	}
	export class Status {
	    running: boolean;
	    mode: string;
	    iface: string;
	    started: string;
	
	    static createFrom(source: any = {}) {
	        return new Status(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.running = source["running"];
	        this.mode = source["mode"];
	        this.iface = source["iface"];
	        this.started = source["started"];
	    }
	}

}

