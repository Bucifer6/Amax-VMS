#include "file_dialog.h"

#include <flutter/standard_method_codec.h>
#include <shobjidl.h>

#include <optional>
#include <string>
#include <thread>
#include <vector>

#include "utils.h"

namespace {

using flutter::EncodableList;
using flutter::EncodableMap;
using flutter::EncodableValue;

std::wstring Wide(const std::string& utf8) {
  if (utf8.empty()) return std::wstring();
  int n = ::MultiByteToWideChar(CP_UTF8, 0, utf8.data(),
                                static_cast<int>(utf8.size()), nullptr, 0);
  std::wstring out(n, L'\0');
  ::MultiByteToWideChar(CP_UTF8, 0, utf8.data(),
                        static_cast<int>(utf8.size()), out.data(), n);
  return out;
}

const EncodableValue* Field(const EncodableMap& map, const char* key) {
  auto it = map.find(EncodableValue(key));
  return it == map.end() ? nullptr : &it->second;
}

struct Filter {
  std::wstring label;
  std::wstring spec;  // "*.zip;*.ZIP"
  std::wstring first_extension;
};

struct Request {
  bool save = false;
  HWND owner = nullptr;
  std::vector<Filter> filters;
  std::wstring suggested_name;
  std::unique_ptr<flutter::MethodResult<EncodableValue>> result;
  // Filled in by the dialog thread.
  std::optional<std::string> path;
  std::string error;
};

// Shows the dialog on the calling thread, which must not be the app's
// main thread. Fills request->path, or request->error on failure.
void ShowDialog(Request* request) {
  HRESULT hr = ::CoInitializeEx(
      nullptr, COINIT_APARTMENTTHREADED | COINIT_DISABLE_OLE1DDE);
  if (FAILED(hr)) {
    request->error = "could not start the file dialog";
    return;
  }
  IFileDialog* dialog = nullptr;
  hr = ::CoCreateInstance(
      request->save ? CLSID_FileSaveDialog : CLSID_FileOpenDialog, nullptr,
      CLSCTX_INPROC_SERVER, IID_PPV_ARGS(&dialog));
  if (SUCCEEDED(hr)) {
    std::vector<COMDLG_FILTERSPEC> specs;
    for (const auto& f : request->filters) {
      specs.push_back({f.label.c_str(), f.spec.c_str()});
    }
    if (!specs.empty()) {
      dialog->SetFileTypes(static_cast<UINT>(specs.size()), specs.data());
      dialog->SetFileTypeIndex(1);
      if (!request->filters[0].first_extension.empty()) {
        dialog->SetDefaultExtension(
            request->filters[0].first_extension.c_str());
      }
    }
    FILEOPENDIALOGOPTIONS options = 0;
    dialog->GetOptions(&options);
    options |= FOS_FORCEFILESYSTEM | FOS_NOCHANGEDIR;
    options |= request->save ? FOS_OVERWRITEPROMPT
                             : (FOS_FILEMUSTEXIST | FOS_PATHMUSTEXIST);
    dialog->SetOptions(options);
    if (!request->suggested_name.empty()) {
      dialog->SetFileName(request->suggested_name.c_str());
    }
    hr = dialog->Show(request->owner);
    if (SUCCEEDED(hr)) {
      IShellItem* item = nullptr;
      if (SUCCEEDED(dialog->GetResult(&item))) {
        PWSTR name = nullptr;
        if (SUCCEEDED(item->GetDisplayName(SIGDN_FILESYSPATH, &name))) {
          request->path = Utf8FromUtf16(name);
          ::CoTaskMemFree(name);
        } else {
          request->error = "that is not a file on this computer";
        }
        item->Release();
      }
    } else if (hr != HRESULT_FROM_WIN32(ERROR_CANCELLED)) {
      request->error = "the file dialog failed";
    }
    dialog->Release();
  } else {
    request->error = "could not open the file dialog";
  }
  ::CoUninitialize();
}

}  // namespace

FileDialogChannel::FileDialogChannel(flutter::BinaryMessenger* messenger,
                                     HWND owner)
    : owner_(owner) {
  channel_ = std::make_unique<flutter::MethodChannel<EncodableValue>>(
      messenger, "amax/file_dialog",
      &flutter::StandardMethodCodec::GetInstance());
  channel_->SetMethodCallHandler([this](const auto& call, auto result) {
    OnCall(call, std::move(result));
  });
}

FileDialogChannel::~FileDialogChannel() {
  if (channel_) channel_->SetMethodCallHandler(nullptr);
}

void FileDialogChannel::OnCall(
    const flutter::MethodCall<EncodableValue>& call,
    std::unique_ptr<flutter::MethodResult<EncodableValue>> result) {
  const bool save = call.method_name() == "save";
  if (!save && call.method_name() != "open") {
    result->NotImplemented();
    return;
  }
  if (open_.exchange(true)) {
    // One dialog at a time; the window is disabled while one is open.
    result->Success();
    return;
  }
  auto request = std::make_unique<Request>();
  request->save = save;
  request->owner = owner_;
  if (const auto* args = std::get_if<EncodableMap>(call.arguments())) {
    if (const auto* groups = Field(*args, "groups")) {
      if (const auto* list = std::get_if<EncodableList>(groups)) {
        for (const auto& g : *list) {
          const auto* group = std::get_if<EncodableMap>(&g);
          if (!group) continue;
          Filter filter;
          if (const auto* label = Field(*group, "label")) {
            if (const auto* s = std::get_if<std::string>(label)) {
              filter.label = Wide(*s);
            }
          }
          if (const auto* exts = Field(*group, "extensions")) {
            if (const auto* el = std::get_if<EncodableList>(exts)) {
              for (const auto& e : *el) {
                const auto* s = std::get_if<std::string>(&e);
                if (!s || s->empty()) continue;
                if (filter.first_extension.empty()) {
                  filter.first_extension = Wide(*s);
                }
                if (!filter.spec.empty()) filter.spec += L";";
                filter.spec += L"*." + Wide(*s);
              }
            }
          }
          if (filter.spec.empty()) filter.spec = L"*.*";
          if (filter.label.empty()) filter.label = L"Files";
          request->filters.push_back(std::move(filter));
        }
      }
    }
    if (const auto* name = Field(*args, "suggestedName")) {
      if (const auto* s = std::get_if<std::string>(name)) {
        request->suggested_name = Wide(*s);
      }
    }
  }
  request->result = std::move(result);
  Request* raw = request.release();
  HWND owner = owner_;
  std::thread([raw, owner]() {
    ShowDialog(raw);
    // Answer on the main thread: Flutter results must be sent there.
    if (!::PostMessage(owner, kDoneMessage, 0,
                       reinterpret_cast<LPARAM>(raw))) {
      // The window is gone; nobody is waiting any more. The result is
      // dropped without being answered, as the engine has shut down.
      raw->result.release();
      delete raw;
    }
  }).detach();
}

bool FileDialogChannel::HandleMessage(UINT message, WPARAM, LPARAM lparam) {
  if (message != kDoneMessage) return false;
  std::unique_ptr<Request> request(reinterpret_cast<Request*>(lparam));
  open_ = false;
  if (!request->error.empty()) {
    request->result->Error("file_dialog", request->error);
  } else if (request->path) {
    request->result->Success(EncodableValue(*request->path));
  } else {
    request->result->Success();
  }
  return true;
}
