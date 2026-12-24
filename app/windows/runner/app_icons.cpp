#include "app_icons.h"

#include <commctrl.h>
#include <commoncontrols.h>
#include <shellapi.h>
#include <shlobj.h>
#include <tlhelp32.h>
#include <wincodec.h>
#include <wrl/client.h>

#include <thread>
#include <utility>

#pragma comment(lib, "windowscodecs.lib")

namespace {

// Resolve a saved executable name after restarting the UI.
std::wstring RunningPath(const std::wstring& name) {
  HANDLE snapshot = CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS, 0);
  if (snapshot == INVALID_HANDLE_VALUE) return {};
  PROCESSENTRY32W entry{};
  entry.dwSize = sizeof(entry);
  std::wstring path;
  for (BOOL ok = Process32FirstW(snapshot, &entry); ok;
       ok = Process32NextW(snapshot, &entry)) {
    if (_wcsicmp(entry.szExeFile, name.c_str()) != 0) continue;
    HANDLE process = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, FALSE,
                                 entry.th32ProcessID);
    if (!process) continue;
    wchar_t buffer[MAX_PATH];
    DWORD size = MAX_PATH;
    if (QueryFullProcessImageNameW(process, 0, buffer, &size)) {
      path.assign(buffer, size);
    }
    CloseHandle(process);
    if (!path.empty()) break;
  }
  CloseHandle(snapshot);
  return path;
}

std::vector<uint8_t> AppIcon(std::wstring path) {
  SHFILEINFOW info{};
  DWORD_PTR images = 0;
  if (path.rfind(L"shell:AppsFolder\\", 0) == 0) {
    // A Store app keeps its icon in the package, not in the program.
    PIDLIST_ABSOLUTE item = nullptr;
    if (FAILED(SHParseDisplayName(path.c_str(), nullptr, &item, 0, nullptr))) {
      return {};
    }
    images = SHGetFileInfoW(reinterpret_cast<const wchar_t*>(item), 0, &info,
                            sizeof(info), SHGFI_PIDL | SHGFI_SYSICONINDEX);
    CoTaskMemFree(item);
  } else {
    if (path.find_first_of(L"/\\") == std::wstring::npos) {
      path = RunningPath(path);
    }
    if (path.size() < 3 || path[1] != L':' ||
        GetDriveTypeW(path.substr(0, 3).c_str()) != DRIVE_FIXED) {
      return {};
    }
    images = SHGetFileInfoW(path.c_str(), 0, &info, sizeof(info),
                            SHGFI_SYSICONINDEX);
  }
  using Microsoft::WRL::ComPtr;
  // SHGetFileInfo itself has no icon above 32 pixels, this list has 48.
  ComPtr<IImageList> list;
  HICON icon = nullptr;
  if (!images || FAILED(SHGetImageList(SHIL_EXTRALARGE, IID_PPV_ARGS(&list))) ||
      FAILED(list->GetIcon(info.iIcon, ILD_TRANSPARENT, &icon))) {
    return {};
  }
  // WIC preserves the shell icon's alpha channel and legacy mask.
  ComPtr<IWICImagingFactory> factory;
  ComPtr<IWICBitmap> bitmap;
  const bool loaded =
      SUCCEEDED(CoCreateInstance(CLSID_WICImagingFactory, nullptr,
                                 CLSCTX_INPROC_SERVER, IID_PPV_ARGS(&factory))) &&
      SUCCEEDED(factory->CreateBitmapFromHICON(icon, &bitmap));
  DestroyIcon(icon);
  if (!loaded) return {};

  ComPtr<IStream> stream;
  ComPtr<IWICBitmapEncoder> encoder;
  ComPtr<IWICBitmapFrameEncode> frame;
  STATSTG stat{};
  if (FAILED(CreateStreamOnHGlobal(nullptr, TRUE, &stream)) ||
      FAILED(factory->CreateEncoder(GUID_ContainerFormatPng, nullptr, &encoder)) ||
      FAILED(encoder->Initialize(stream.Get(), WICBitmapEncoderNoCache)) ||
      FAILED(encoder->CreateNewFrame(&frame, nullptr)) ||
      FAILED(frame->Initialize(nullptr)) ||
      FAILED(frame->WriteSource(bitmap.Get(), nullptr)) ||
      FAILED(frame->Commit()) || FAILED(encoder->Commit()) ||
      FAILED(stream->Stat(&stat, STATFLAG_NONAME)) ||
      FAILED(stream->Seek({}, STREAM_SEEK_SET, nullptr))) {
    return {};
  }
  std::vector<uint8_t> bytes(stat.cbSize.LowPart);
  if (stream->Read(bytes.data(), stat.cbSize.LowPart, nullptr) != S_OK) return {};
  return bytes;
}

}  // namespace

// The thread holds its own reference, so a slow icon cannot delay the exit.
struct AppIcons::Shared {
  std::mutex mutex;
  std::condition_variable wake;
  std::deque<std::pair<int, std::wstring>> wanted;
  std::vector<std::pair<int, std::vector<uint8_t>>> done;
  bool stop = false;
};

AppIcons::AppIcons(HWND window, UINT message)
    : shared_(std::make_shared<Shared>()) {
  std::thread([shared = shared_, window, message] {
    const HRESULT com = CoInitializeEx(nullptr, COINIT_APARTMENTTHREADED);
    std::unique_lock<std::mutex> lock(shared->mutex);
    while (true) {
      shared->wake.wait(
          lock, [&] { return shared->stop || !shared->wanted.empty(); });
      if (shared->stop) break;
      auto [id, path] = std::move(shared->wanted.front());
      shared->wanted.pop_front();
      lock.unlock();
      auto icon = AppIcon(std::move(path));
      lock.lock();
      if (shared->stop) break;
      shared->done.emplace_back(id, std::move(icon));
      PostMessageW(window, message, 0, 0);
    }
    lock.unlock();
    if (SUCCEEDED(com)) CoUninitialize();
  }).detach();
}

AppIcons::~AppIcons() {
  {
    std::lock_guard<std::mutex> lock(shared_->mutex);
    shared_->stop = true;
  }
  shared_->wake.notify_one();
  for (auto& [id, result] : waiting_) result->Success();
}

void AppIcons::Load(std::wstring path, Result result) {
  const int id = next_id_++;
  waiting_[id] = std::move(result);
  {
    std::lock_guard<std::mutex> lock(shared_->mutex);
    shared_->wanted.emplace_back(id, std::move(path));
  }
  shared_->wake.notify_one();
}

void AppIcons::Deliver() {
  std::vector<std::pair<int, std::vector<uint8_t>>> done;
  {
    std::lock_guard<std::mutex> lock(shared_->mutex);
    done.swap(shared_->done);
  }
  for (auto& [id, icon] : done) {
    auto it = waiting_.find(id);
    if (it == waiting_.end()) continue;
    if (icon.empty()) {
      it->second->Success();
    } else {
      it->second->Success(flutter::EncodableValue(std::move(icon)));
    }
    waiting_.erase(it);
  }
}
