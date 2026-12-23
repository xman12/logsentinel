import Foundation
import Security

enum DesktopKey {
    static func load(directory: URL) throws -> String {
        let marker = directory.appendingPathComponent("key-id")
        let database = directory.appendingPathComponent("logsentinel.db")
        let legacy = directory.appendingPathComponent(".secret.key")
        let files = FileManager.default
        let existing = files.fileExists(atPath: marker.path)
        let account = existing ? try String(contentsOf: marker, encoding: .utf8) : UUID().uuidString
        let query: [String:Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: "local.logsentinel.desktop",
            kSecAttrAccount as String: account
        ]
        if existing {
            var result: CFTypeRef?
            let status = SecItemCopyMatching(query.merging([kSecReturnData as String:true]) { _,new in new } as CFDictionary,&result)
            guard status == errSecSuccess, let bytes = result as? Data,
                  let key = String(data:bytes,encoding:.utf8), !key.isEmpty else {
                throw NSError(domain:NSOSStatusErrorDomain,code:Int(status))
            }
            return key
        }
        let key: String
        if files.fileExists(atPath:database.path) {
            key = try String(contentsOf:legacy,encoding:.utf8).trimmingCharacters(in:.whitespacesAndNewlines)
            guard !key.isEmpty else {throw CocoaError(.fileReadCorruptFile)}
        } else {
            var bytes = [UInt8](repeating:0,count:32)
            let status = SecRandomCopyBytes(kSecRandomDefault,bytes.count,&bytes)
            guard status == errSecSuccess else {throw NSError(domain:NSOSStatusErrorDomain,code:Int(status))}
            key = Data(bytes).base64EncodedString()
        }
        let status = SecItemAdd(query.merging([kSecValueData as String:Data(key.utf8)]) { _,new in new } as CFDictionary,nil)
        guard status == errSecSuccess else {throw NSError(domain:NSOSStatusErrorDomain,code:Int(status))}
        try account.write(to:marker,atomically:true,encoding:.utf8)
        if files.fileExists(atPath:legacy.path) {try files.removeItem(at:legacy)}
        return key
    }
}
